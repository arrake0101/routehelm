package ssh

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
)

func TestIsClosedSessionErrWinsockAbortedAndStaleClient(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"WSAECONNABORTED_10053", &net.OpError{Op: "write", Net: "tcp", Err: os.NewSyscallError("wsasend", syscall.Errno(10053))}, true},
		{"WSAECONNRESET_10054", syscall.Errno(10054), true},
		{"ERROR_NETNAME_DELETED_64", syscall.Errno(64), true},
		{"ERROR_BROKEN_PIPE_109", syscall.Errno(109), true},
		{"ERROR_OPERATION_ABORTED_995", syscall.Errno(995), true},
		{"ERROR_CONNECTION_ABORTED_1236", syscall.Errno(1236), true},
		{"wsasend_string", errors.New("write tcp 127.0.0.1:56124->127.0.0.1:55566: wsasend: An established connection was aborted by the software in your host machine."), true},
		{"wsarecv_string", errors.New("wsarecv: An existing connection was forcibly closed"), true},
		{"sftp_conn_lost", fmt.Errorf("wrap: %w", sftp.ErrSSHFxConnectionLost), true},
		{"unrelated_err", errors.New("some custom validation failure"), false},
	}
	for _, tc := range cases {
		if got := isClosedTransportErr(tc.err); got != tc.want {
			t.Errorf("%s: isClosedTransportErr(%v) = %v, want %v", tc.name, tc.err, got, tc.want)
		}
		sess := &PTYSession{closed: false}
		if got := isClosedSessionErr(sess, tc.err); got != tc.want {
			t.Errorf("%s: isClosedSessionErr(open, %v) = %v, want %v", tc.name, tc.err, got, tc.want)
		}
	}

	// Even when err is non-transport/nil, a closed or evicted pooledClient must mark session closed before s.closed flips
	mgr := NewManager(nil, nil, nil, nil, nil)
	fakeClient := &gossh.Client{}
	pc := &pooledClient{
		hostID:   "h1",
		client:   fakeClient,
		cancelKA: func() {},
	}
	mgr.mu.Lock()
	mgr.clients["h1"] = pc
	mgr.mu.Unlock()

	sess := &PTYSession{
		ID:     "pty_1",
		HostID: "h1",
		mgr:    mgr,
		client: fakeClient,
		closed: false,
	}
	if isClosedSessionErr(sess, errors.New("unrelated")) {
		t.Fatalf("expected active pooledClient + unrelated error to return false")
	}

	pc.closed.Store(true)
	if !isClosedSessionErr(sess, errors.New("unrelated")) {
		t.Fatalf("expected closed pooledClient to classify as closed session even before s.closed flips")
	}

	pc.closed = atomic.Bool{}
	mgr.mu.Lock()
	delete(mgr.clients, "h1")
	mgr.mu.Unlock()
	if !isClosedSessionErr(sess, errors.New("unrelated")) {
		t.Fatalf("expected evicted pooledClient to classify as closed session")
	}
}

func TestStreamingOutputWriterSuppressMarkerZeroLeak(t *testing.T) {
	marker := "__RH_META_BEGIN_0123456789abcdef0123456789abcdef"
	secretB64 := "U0VDUkVUX1RPS0VOX1dBVkUzMQ=="
	trailer := marker + "\n__RH_SEC_B64:" + secretB64 + "\n__RH_OUT_B64:eyJvayI6dHJ1ZX0=\n__RH_EXIT:0\n"

	cases := []struct {
		name       string
		stdoutPart string
		chunkMode  string // "1byte" | "random" | "full" | "split_marker"
		withCb     bool
	}{
		{"1byte_chunks_with_cb", "line1\nline2\n", "1byte", true},
		{"1byte_chunks_no_cb", "line1\nline2\n", "1byte", false},
		{"random_chunks_with_cb", "hello world\nsecond line\n", "random", true},
		{"no_trailing_newline_midline_marker", "partial-no-newline", "1byte", true},
		{"split_across_2048_partial_flush_boundary", strings.Repeat("A", 2040), "split_marker", true},
		{"pem_block_before_marker", "ok\n-----BEGIN PRIVATE KEY-----\nabc123\n-----END PRIVATE KEY-----\nafter\n", "random", true},
		{"unclosed_pem_before_marker", "ok\n-----BEGIN PRIVATE KEY-----\nabc123\n", "1byte", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			full := []byte(tc.stdoutPart + trailer)
			stdoutBuf := &boundedBuffer{limit: 1 << 20}
			metaBuf := &boundedBuffer{limit: maxMetaOutputBytes}
			var cbMu sync.Mutex
			var streamed strings.Builder
			var onChunk func(stream, chunk string)
			if tc.withCb {
				onChunk = func(_ string, chunk string) {
					streamed.WriteString(chunk)
				}
			}
			w := &streamingOutputWriter{
				buf:            stdoutBuf,
				metaBuf:        metaBuf,
				suppressMarker: []byte(marker),
				stream:         "stdout",
				onChunk:        onChunk,
				cbMu:           &cbMu,
			}

			switch tc.chunkMode {
			case "1byte":
				for i := 0; i < len(full); i++ {
					if _, err := w.Write(full[i : i+1]); err != nil {
						t.Fatalf("Write 1-byte: %v", err)
					}
				}
			case "random":
				rng := rand.New(rand.NewSource(42))
				for pos := 0; pos < len(full); {
					step := rng.Intn(17) + 1
					if pos+step > len(full) {
						step = len(full) - pos
					}
					if _, err := w.Write(full[pos : pos+step]); err != nil {
						t.Fatalf("Write random: %v", err)
					}
					pos += step
				}
			case "split_marker":
				// Force chunk boundary right inside the marker straddling byte 2048!
				splitAt := 2048
				if splitAt > len(full) {
					splitAt = len(full) / 2
				}
				_, _ = w.Write(full[:splitAt])
				_, _ = w.Write(full[splitAt : splitAt+7])
				_, _ = w.Write(full[splitAt+7:])
			default:
				_, _ = w.Write(full)
			}
			w.Flush()

			gotStdout := stdoutBuf.String()
			gotStream := streamed.String()
			gotMeta := metaBuf.String()

			if gotStdout != tc.stdoutPart {
				t.Fatalf("stdout mismatch:\n got=%q\nwant=%q", gotStdout, tc.stdoutPart)
			}
			if tc.withCb && gotStream != tc.stdoutPart {
				t.Fatalf("streamed callback mismatch:\n got=%q\nwant=%q", gotStream, tc.stdoutPart)
			}
			if gotMeta != trailer {
				t.Fatalf("metaBuf mismatch:\n got=%q\nwant=%q", gotMeta, trailer)
			}
			for _, forbidden := range []string{marker, "__RH_META_BEGIN_", "__RH_SEC_B64", secretB64, "__RH_OUT_B64", "__RH_EXIT:"} {
				if strings.Contains(gotStdout, forbidden) {
					t.Fatalf("forbidden token %q leaked into stdoutBuf", forbidden)
				}
				if strings.Contains(gotStream, forbidden) {
					t.Fatalf("forbidden token %q leaked into onChunk", forbidden)
				}
			}
			if !bytes.HasPrefix([]byte(gotMeta), []byte(marker)) {
				t.Fatalf("expected metaBuf to start with marker")
			}
		})
	}
}
