package playbackgateway

import (
	"io"
	"io/fs"
	"net/http"
	"os"

	"github.com/konghang/ember/backend/internal/services/embytoken"
	"github.com/konghang/ember/backend/internal/services/playbacksource"
)

// serveLocalOrFallback 在证明已核验且 115 未产生 302 时尝试本地媒体源，未命中再透明回退 Emby。
// 本地源未启用时直接回退，决策与日志保持现状；本地命中不建立或续期 115 租约。
func (gateway *Gateway) serveLocalOrFallback(
	writer http.ResponseWriter,
	request *http.Request,
	fallbackRequest *http.Request,
	decision videoDecision,
	principal embytoken.Principal,
	fallbackSource string,
	proof PlaybackProof,
) {
	if !gateway.localMedia.enabled() {
		gateway.proxyVideoFallback(writer, fallbackRequest, decision, principal, fallbackSource)
		return
	}
	file, info, reason := gateway.localMedia.open(proof.Path, proof.Size)
	if file == nil {
		decision.LocalReason = reason
		gateway.proxyVideoFallback(writer, fallbackRequest, decision, principal, fallbackSource)
		return
	}
	defer file.Close()
	gateway.serveLocalMedia(writer, request, decision, principal, proof, file, info)
}

// serveLocalMedia 交给标准库处理 Range、HEAD 与条件请求，并写一条 decision=local 的最终日志。
// 响应头发出后无法再回退 Emby，写入失败只记录为客户端断开或传输中断。
func (gateway *Gateway) serveLocalMedia(
	writer http.ResponseWriter,
	request *http.Request,
	decision videoDecision,
	principal embytoken.Principal,
	proof PlaybackProof,
	file *os.File,
	info fs.FileInfo,
) {
	if decision.MediaPath == "" {
		decision.MediaPath = proof.Path
	}
	decision.Decision = "local"
	decision.LocalSizeVerified = proof.Size > 0
	gateway.recordPlaybackSource(request.Context(), principal, proof.ItemID, playbacksource.Record{
		Source: playbacksource.SourceLocal,
	})
	writer.Header().Set("Content-Type", localMediaContentType(proof.Container))
	writer.Header().Set("Cache-Control", "no-store")
	recorder := &localMediaResponseWriter{ResponseWriter: writer}
	http.ServeContent(recorder, request, "", info.ModTime(), file)
	decision.StatusCode = recorder.status
	decision.LocalResult = recorder.result(request)
	gateway.logVideoDecision(decision)
}

// localMediaResponseWriter 记录本地响应的状态码与传输错误，并保留底层 ReaderFrom 以便使用 sendfile。
type localMediaResponseWriter struct {
	http.ResponseWriter
	status      int
	transferErr error
}

// WriteHeader 记录首个状态码后交给底层响应。
func (writer *localMediaResponseWriter) WriteHeader(status int) {
	if writer.status == 0 {
		writer.status = status
	}
	writer.ResponseWriter.WriteHeader(status)
}

// Write 记录隐式 200 与首个写入错误。
func (writer *localMediaResponseWriter) Write(content []byte) (int, error) {
	if writer.status == 0 {
		writer.status = http.StatusOK
	}
	written, err := writer.ResponseWriter.Write(content)
	writer.recordError(err)
	return written, err
}

// ReadFrom 优先使用底层 ReaderFrom（文件到 TCP 时可走 sendfile），否则退回普通复制。
func (writer *localMediaResponseWriter) ReadFrom(reader io.Reader) (int64, error) {
	if writer.status == 0 {
		writer.status = http.StatusOK
	}
	var copied int64
	var err error
	if readerFrom, ok := writer.ResponseWriter.(io.ReaderFrom); ok {
		copied, err = readerFrom.ReadFrom(reader)
	} else {
		copied, err = io.Copy(struct{ io.Writer }{writer.ResponseWriter}, reader)
	}
	writer.recordError(err)
	return copied, err
}

// recordError 记录首个传输错误，用于区分 localResult。
func (writer *localMediaResponseWriter) recordError(err error) {
	if err != nil && writer.transferErr == nil {
		writer.transferErr = err
	}
}

// Unwrap 供 http.ResponseController 访问底层连接能力。
func (writer *localMediaResponseWriter) Unwrap() http.ResponseWriter {
	return writer.ResponseWriter
}

// result 区分正常完成、客户端主动断开（拖动进度等）与其他传输中断。
func (writer *localMediaResponseWriter) result(request *http.Request) string {
	switch {
	case writer.transferErr == nil:
		return "completed"
	case request.Context().Err() != nil:
		return "client_closed"
	default:
		return "interrupted"
	}
}
