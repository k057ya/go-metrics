package repository

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"
)

type FileAuditListener struct {
	path string
	mu   sync.Mutex
}

func NewFileAuditListener(path string) *FileAuditListener {
	return &FileAuditListener{path: path}
}

func (l *FileAuditListener) WriteEvent(event AuditEvent) (err error) {
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	file, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, file.Close())
	}()

	// У существующего файла последняя строка может быть без перевода строки.
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() > 0 {
		var last [1]byte
		if _, err := file.ReadAt(last[:], info.Size()-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			data = append([]byte{'\n'}, data...)
		}
	}

	_, err = file.Write(append(data, '\n'))
	return err
}

type HTTPAuditListener struct {
	url    string
	client *http.Client
}

func NewHTTPAuditListener(url string) *HTTPAuditListener {
	return &HTTPAuditListener{
		url: url,
		client: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (l *HTTPAuditListener) WriteEvent(event AuditEvent) error {
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}

	resp, err := l.client.Post(l.url, "application/json", bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("audit receiver returned %s", resp.Status)
	}
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}
