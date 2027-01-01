package httpapi

import "net/http"

// statusRecorder records the status and keeps streaming working.
type statusRecorder struct {
	http.ResponseWriter

	status int
}

// bodyDiscarder keeps an answer's status and headers, and drops its body.
type bodyDiscarder struct {
	http.ResponseWriter

	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// Flush passes through so streamed responses aren't buffered.
func (s *statusRecorder) Flush() {
	if flusher, ok := s.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Unwrap lets http.ResponseController reach the connection.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *statusRecorder) statusOrOK() int {
	if s.status == 0 {
		return http.StatusOK
	}
	return s.status
}

func (s *bodyDiscarder) WriteHeader(status int) { s.status = status }

func (s *bodyDiscarder) Write(body []byte) (int, error) { return len(body), nil }
