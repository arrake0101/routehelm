package ssh

import (
	"errors"
	"fmt"
	"net"
	"os"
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
