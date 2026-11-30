package playbackgateway

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRequestStatusWriterReadFromPreservesResult 确认流式复制保留正文、状态及底层错误。
func TestRequestStatusWriterReadFromPreservesResult(t *testing.T) {
	content := strings.Repeat("0123456789abcdef", 4)
	readErr := errors.New("fixture stream interrupted")
	for _, tc := range []struct {
		name   string
		status int
		err    error
		bytes  int
	}{
		{name: "implicit 200", bytes: len(content)},
		{name: "explicit 206", status: http.StatusPartialContent, bytes: len(content)},
		{name: "interrupted 206", status: http.StatusPartialContent, err: readErr, bytes: 16},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := &readerFromResponseWriter{ResponseRecorder: httptest.NewRecorder(), readFromErr: tc.err}
			writer := &requestStatusWriter{ResponseWriter: response}
			wantStatus := http.StatusOK
			if tc.status != 0 {
				writer.WriteHeader(tc.status)
				wantStatus = tc.status
			}

			copied, err := io.Copy(writer, struct{ io.Reader }{strings.NewReader(content)})

			if copied != int64(tc.bytes) || !errors.Is(err, tc.err) || response.Body.String() != content[:tc.bytes] {
				t.Fatalf("copy = %d err=%v body=%q", copied, err, response.Body.String())
			}
			if response.readFromCalls != 1 || writer.statusCode != wantStatus || response.Code != wantStatus {
				t.Fatalf("ReadFrom calls=%d status=%d response=%d", response.readFromCalls, writer.statusCode, response.Code)
			}
		})
	}
}

// TestRequestStatusWriterReadFromWithoutCapability 确认普通 ResponseWriter 仍可复制并记录隐式状态。
func TestRequestStatusWriterReadFromWithoutCapability(t *testing.T) {
	response := httptest.NewRecorder()
	writer := &requestStatusWriter{ResponseWriter: response}
	copied, err := io.Copy(writer, struct{ io.Reader }{strings.NewReader("fixture body")})
	if err != nil || copied != 12 || response.Body.String() != "fixture body" {
		t.Fatalf("copy = %d err=%v body=%q", copied, err, response.Body.String())
	}
	if writer.statusCode != http.StatusOK || response.Code != http.StatusOK {
		t.Fatalf("status=%d response=%d", writer.statusCode, response.Code)
	}
}

// readerFromResponseWriter 记录底层流式复制调用，并可模拟复制中断。
type readerFromResponseWriter struct {
	*httptest.ResponseRecorder
	readFromCalls int
	readFromErr   error
}

// ReadFrom 复制响应正文，错误场景保留已发送的前缀字节。
func (writer *readerFromResponseWriter) ReadFrom(reader io.Reader) (int64, error) {
	writer.readFromCalls++
	destination := struct{ io.Writer }{writer.ResponseRecorder}
	if writer.readFromErr != nil {
		copied, _ := io.CopyN(destination, reader, 16)
		return copied, writer.readFromErr
	}
	return io.Copy(destination, reader)
}
