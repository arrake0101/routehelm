package proxyservice

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

const (
	httpMethodGet  = "GET"
	httpMethodPost = "POST"

	statusOK                  = 200
	statusBadRequest          = 400
	statusUnauthorized        = 401
	statusNotFound            = 404
	statusMethodNotAllowed    = 405
	statusPayloadTooLarge     = 413
	statusInternalServerError = 500

	ipcReadHeaderTimeout  = 5 * time.Second
	ipcReadBodyTimeout    = 10 * time.Second
	ipcWriteTimeout       = 10 * time.Second
	ipcClientTimeout      = 10 * time.Second
	ipcMaxStartLineBytes  = 4096
	ipcMaxHeaderLineBytes = 8192
	ipcMaxHeaderCount     = 64
	ipcMaxRequestBody     = 64 * 1024
	ipcMaxStopBody        = 16 * 1024
	ipcMaxResponseBody    = 4 << 20
)

var (
	errMalformedHTTP = errors.New("malformed HTTP/1.1 frame")
	errBodyTooLarge  = errors.New("HTTP message body exceeds limit")
)

type ipcHTTPRequest struct {
	Method   string
	Path     string
	RawQuery string
	Headers  map[string]string
	Body     []byte
}

func (r *ipcHTTPRequest) Header(name string) string {
	if r == nil || r.Headers == nil {
		return ""
	}
	return r.Headers[strings.ToLower(name)]
}

func (r *ipcHTTPRequest) QueryParam(key string) string {
	if r == nil || r.RawQuery == "" {
		return ""
	}
	for _, pair := range strings.Split(r.RawQuery, "&") {
		if pair == "" {
			continue
		}
		k, v, hasEq := strings.Cut(pair, "=")
		if k == key {
			if !hasEq {
				return ""
			}
			return v
		}
	}
	return ""
}

type ipcHTTPResponse struct {
	StatusCode int
	Headers    map[string]string
	Body       []byte
}

func httpStatusText(code int) string {
	switch code {
	case statusOK:
		return "OK"
	case statusBadRequest:
		return "Bad Request"
	case statusUnauthorized:
		return "Unauthorized"
	case statusNotFound:
		return "Not Found"
	case statusMethodNotAllowed:
		return "Method Not Allowed"
	case statusPayloadTooLarge:
		return "Payload Too Large"
	case statusInternalServerError:
		return "Internal Server Error"
	default:
		return "Unknown"
	}
}

func isValidHTTPToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if isAlphaNum {
			continue
		}
		switch c {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		default:
			return false
		}
	}
	return true
}

func hasInvalidHeaderValueChars(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 0 || c == '\r' || c == '\n' || (c < 0x20 && c != '\t') || c == 0x7f {
			return true
		}
	}
	return false
}

func hasInvalidRequestTargetChars(s string) bool {
	if s == "" || s[0] != '/' {
		return true
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c >= 0x7f {
			return true
		}
	}
	return false
}

func parseNonNegativeDecimal(s string) (int64, error) {
	if s == "" {
		return 0, errMalformedHTTP
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, errMalformedHTTP
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, errMalformedHTTP
	}
	return n, nil
}

// readHTTPLine reads a single CRLF- or LF-terminated line bounded by maxBytes.
// It returns io.EOF only when zero bytes were read before EOF.
func readHTTPLine(br *bufio.Reader, maxBytes int) (string, error) {
	var buf []byte
	for {
		frag, err := br.ReadSlice('\n')
		if len(buf)+len(frag) > maxBytes {
			return "", fmt.Errorf("%w: line exceeds %d bytes", errMalformedHTTP, maxBytes)
		}
		if len(frag) > 0 {
			buf = append(buf, frag...)
		}
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(buf) == 0 {
				return "", io.EOF
			}
			return "", fmt.Errorf("%w: truncated line before CRLF", errMalformedHTTP)
		}
		return "", err
	}

	line := buf[:len(buf)-1] // strip trailing '\n'
	if len(line) > 0 && line[len(line)-1] == '\r' {
		line = line[:len(line)-1]
	}
	if bytes.IndexByte(line, '\r') >= 0 || bytes.IndexByte(line, 0) >= 0 {
		return "", fmt.Errorf("%w: bare CR or NUL in line", errMalformedHTTP)
	}
	return string(line), nil
}

func readHTTPHeaders(br *bufio.Reader) (map[string]string, int64, bool, bool, error) {
	headers := make(map[string]string, 8)
	var (
		contentLength    int64
		hasContentLength bool
		chunked          bool
	)

	for i := 0; i < ipcMaxHeaderCount; i++ {
		line, err := readHTTPLine(br, ipcMaxHeaderLineBytes)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, 0, false, false, fmt.Errorf("%w: unexpected EOF in headers", errMalformedHTTP)
			}
			return nil, 0, false, false, err
		}
		if line == "" {
			if hasContentLength && chunked {
				return nil, 0, false, false, fmt.Errorf("%w: both Content-Length and Transfer-Encoding present", errMalformedHTTP)
			}
			return headers, contentLength, hasContentLength, chunked, nil
		}
		if line[0] == ' ' || line[0] == '\t' {
			return nil, 0, false, false, fmt.Errorf("%w: obsolete header line folding not allowed", errMalformedHTTP)
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			return nil, 0, false, false, fmt.Errorf("%w: missing header colon", errMalformedHTTP)
		}
		rawName := line[:colon]
		if !isValidHTTPToken(rawName) {
			return nil, 0, false, false, fmt.Errorf("%w: invalid header name", errMalformedHTTP)
		}
		name := strings.ToLower(rawName)
		val := strings.TrimSpace(line[colon+1:])
		if hasInvalidHeaderValueChars(val) {
			return nil, 0, false, false, fmt.Errorf("%w: invalid header value", errMalformedHTTP)
		}

		switch name {
		case "content-length":
			if hasContentLength {
				return nil, 0, false, false, fmt.Errorf("%w: duplicate Content-Length header", errMalformedHTTP)
			}
			n, perr := parseNonNegativeDecimal(val)
			if perr != nil {
				return nil, 0, false, false, fmt.Errorf("%w: invalid Content-Length", errMalformedHTTP)
			}
			contentLength = n
			hasContentLength = true
		case "transfer-encoding":
			if chunked || !strings.EqualFold(val, "chunked") {
				return nil, 0, false, false, fmt.Errorf("%w: unsupported Transfer-Encoding %q", errMalformedHTTP, val)
			}
			chunked = true
		}
		headers[name] = val
	}

	return nil, 0, false, false, fmt.Errorf("%w: too many headers", errMalformedHTTP)
}

func readChunkedBody(br *bufio.Reader, maxBody int64) ([]byte, error) {
	var out bytes.Buffer
	for {
		sizeLine, err := readHTTPLine(br, 128)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("%w: unexpected EOF in chunk size", errMalformedHTTP)
			}
			return nil, err
		}
		if semi := strings.IndexByte(sizeLine, ';'); semi >= 0 {
			sizeLine = sizeLine[:semi]
		}
		sizeLine = strings.TrimSpace(sizeLine)
		if sizeLine == "" {
			return nil, fmt.Errorf("%w: empty chunk size", errMalformedHTTP)
		}
		for i := 0; i < len(sizeLine); i++ {
			c := sizeLine[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return nil, fmt.Errorf("%w: invalid chunk size", errMalformedHTTP)
			}
		}
		chunkLen, err := strconv.ParseInt(sizeLine, 16, 64)
		if err != nil || chunkLen < 0 {
			return nil, fmt.Errorf("%w: invalid chunk size", errMalformedHTTP)
		}
		if chunkLen == 0 {
			// Consume optional trailer lines terminated by an empty line.
			for i := 0; i < ipcMaxHeaderCount; i++ {
				trailer, terr := readHTTPLine(br, ipcMaxHeaderLineBytes)
				if terr != nil {
					return nil, fmt.Errorf("%w: incomplete chunked trailer", errMalformedHTTP)
				}
				if trailer == "" {
					return out.Bytes(), nil
				}
			}
			return nil, fmt.Errorf("%w: too many chunk trailers", errMalformedHTTP)
		}
		if int64(out.Len())+chunkLen > maxBody {
			return nil, errBodyTooLarge
		}
		if _, err := io.CopyN(&out, br, chunkLen); err != nil {
			return nil, fmt.Errorf("%w: truncated chunk payload", errMalformedHTTP)
		}
		// Each chunk payload is followed by CRLF.
		sep, err := readHTTPLine(br, 4)
		if err != nil || sep != "" {
			return nil, fmt.Errorf("%w: missing CRLF after chunk payload", errMalformedHTTP)
		}
	}
}

func readIPCRequest(conn net.Conn, br *bufio.Reader, maxBody int64) (*ipcHTTPRequest, error) {
	if err := conn.SetReadDeadline(time.Now().Add(ipcReadHeaderTimeout)); err != nil {
		return nil, err
	}

	reqLine, err := readHTTPLine(br, ipcMaxStartLineBytes)
	if err != nil {
		return nil, err
	}
	sp1 := strings.IndexByte(reqLine, ' ')
	if sp1 <= 0 {
		return nil, fmt.Errorf("%w: invalid request line", errMalformedHTTP)
	}
	rest := reqLine[sp1+1:]
	sp2 := strings.IndexByte(rest, ' ')
	if sp2 <= 0 || strings.IndexByte(rest[sp2+1:], ' ') >= 0 {
		return nil, fmt.Errorf("%w: invalid request line", errMalformedHTTP)
	}
	method := reqLine[:sp1]
	target := rest[:sp2]
	version := rest[sp2+1:]

	if !isValidHTTPToken(method) {
		return nil, fmt.Errorf("%w: invalid method", errMalformedHTTP)
	}
	if hasInvalidRequestTargetChars(target) {
		return nil, fmt.Errorf("%w: invalid target", errMalformedHTTP)
	}
	if version != "HTTP/1.1" && version != "HTTP/1.0" {
		return nil, fmt.Errorf("%w: unsupported HTTP version %q", errMalformedHTTP, version)
	}

	headers, contentLength, hasContentLength, chunked, err := readHTTPHeaders(br)
	if err != nil {
		return nil, err
	}

	path, rawQuery, _ := strings.Cut(target, "?")
	req := &ipcHTTPRequest{
		Method:   method,
		Path:     path,
		RawQuery: rawQuery,
		Headers:  headers,
	}

	if hasContentLength && contentLength > 0 {
		if contentLength > maxBody {
			return nil, errBodyTooLarge
		}
		if err := conn.SetReadDeadline(time.Now().Add(ipcReadBodyTimeout)); err != nil {
			return nil, err
		}
		body := make([]byte, contentLength)
		if _, err := io.ReadFull(br, body); err != nil {
			return nil, fmt.Errorf("%w: truncated request body: %v", errMalformedHTTP, err)
		}
		req.Body = body
	} else if chunked {
		if err := conn.SetReadDeadline(time.Now().Add(ipcReadBodyTimeout)); err != nil {
			return nil, err
		}
		body, err := readChunkedBody(br, maxBody)
		if err != nil {
			return nil, err
		}
		req.Body = body
	}

	return req, nil
}

func writeIPCRequest(w io.Writer, method, path, token string, body []byte) error {
	if !isValidHTTPToken(method) || hasInvalidRequestTargetChars(path) || hasInvalidHeaderValueChars(token) {
		return fmt.Errorf("%w: invalid outgoing request parameters", errMalformedHTTP)
	}
	var buf bytes.Buffer
	buf.Grow(160 + len(path) + len(token) + len(body))
	buf.WriteString(method)
	buf.WriteByte(' ')
	buf.WriteString(path)
	buf.WriteString(" HTTP/1.1\r\n")
	buf.WriteString("Host: routehelm.service\r\n")
	buf.WriteString("Connection: close\r\n")
	if body != nil {
		buf.WriteString("Content-Type: application/json\r\n")
		buf.WriteString("Content-Length: ")
		buf.WriteString(strconv.Itoa(len(body)))
		buf.WriteString("\r\n")
	} else if method == httpMethodPost {
		buf.WriteString("Content-Length: 0\r\n")
	}
	if token != "" {
		buf.WriteString(HeaderToken)
		buf.WriteString(": ")
		buf.WriteString(token)
		buf.WriteString("\r\n")
	}
	buf.WriteString("\r\n")
	if len(body) > 0 {
		buf.Write(body)
	}
	_, err := w.Write(buf.Bytes())
	return err
}

func readIPCResponse(br *bufio.Reader, maxBody int64) (*ipcHTTPResponse, error) {
	statusLine, err := readHTTPLine(br, ipcMaxStartLineBytes)
	if err != nil {
		return nil, err
	}
	sp1 := strings.IndexByte(statusLine, ' ')
	if sp1 <= 0 {
		return nil, fmt.Errorf("%w: invalid status line", errMalformedHTTP)
	}
	version := statusLine[:sp1]
	if version != "HTTP/1.1" && version != "HTTP/1.0" {
		return nil, fmt.Errorf("%w: unsupported response HTTP version %q", errMalformedHTTP, version)
	}
	rest := statusLine[sp1+1:]
	codeStr := rest
	if sp2 := strings.IndexByte(rest, ' '); sp2 >= 0 {
		codeStr = rest[:sp2]
	}
	if len(codeStr) != 3 {
		return nil, fmt.Errorf("%w: invalid status code %q", errMalformedHTTP, codeStr)
	}
	code64, err := parseNonNegativeDecimal(codeStr)
	if err != nil || code64 < 100 || code64 > 599 {
		return nil, fmt.Errorf("%w: invalid status code %q", errMalformedHTTP, codeStr)
	}

	headers, contentLength, hasContentLength, chunked, err := readHTTPHeaders(br)
	if err != nil {
		return nil, err
	}

	var body []byte
	switch {
	case hasContentLength:
		if contentLength > maxBody {
			return nil, errBodyTooLarge
		}
		if contentLength > 0 {
			body = make([]byte, contentLength)
			if _, err := io.ReadFull(br, body); err != nil {
				return nil, fmt.Errorf("%w: truncated response body: %v", errMalformedHTTP, err)
			}
		}
	case chunked:
		body, err = readChunkedBody(br, maxBody)
		if err != nil {
			return nil, err
		}
	default:
		limited, err := io.ReadAll(io.LimitReader(br, maxBody+1))
		if err != nil {
			return nil, err
		}
		if int64(len(limited)) > maxBody {
			return nil, errBodyTooLarge
		}
		body = limited
	}

	return &ipcHTTPResponse{
		StatusCode: int(code64),
		Headers:    headers,
		Body:       body,
	}, nil
}

func writeIPCJSON(conn net.Conn, status int, v any) {
	payload, err := json.Marshal(v)
	if err != nil {
		status = statusInternalServerError
		payload = []byte(`{"ok":false,"code":"encode_error","error":"failed to encode JSON response"}`)
	}
	payload = append(payload, '\n')

	var buf bytes.Buffer
	buf.Grow(128 + len(payload))
	buf.WriteString("HTTP/1.1 ")
	buf.WriteString(strconv.Itoa(status))
	buf.WriteByte(' ')
	buf.WriteString(httpStatusText(status))
	buf.WriteString("\r\nContent-Type: application/json; charset=utf-8\r\nContent-Length: ")
	buf.WriteString(strconv.Itoa(len(payload)))
	buf.WriteString("\r\nConnection: close\r\n\r\n")
	buf.Write(payload)

	_ = conn.SetWriteDeadline(time.Now().Add(ipcWriteTimeout))
	_, _ = conn.Write(buf.Bytes())
}

func writeIPCJSONError(conn net.Conn, status int, code, msg string) {
	writeIPCJSON(conn, status, map[string]any{
		"ok":    false,
		"code":  code,
		"error": msg,
	})
}
