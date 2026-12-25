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

// FileAuditListener дописывает события аудита в файл по одному JSON-объекту на строку.
type FileAuditListener struct {
	path string
	mu   sync.Mutex
}

// NewFileAuditListener создаёт подписчика, который открывает path при записи события.
func NewFileAuditListener(path string) *FileAuditListener {
	return &FileAuditListener{path: path}
}

// WriteEvent добавляет событие в конец файла, при необходимости создавая файл.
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

// HTTPAuditListener отправляет события аудита в формате JSON по HTTP.
type HTTPAuditListener struct {
	url    string
	client *http.Client
}

// NewHTTPAuditListener создаёт подписчика с таймаутом 10 секунд.
// Клиент не следует перенаправлениям.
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

// WriteEvent отправляет событие методом POST и возвращает ошибку при сбое
// запроса или коде ответа вне диапазона 2xx.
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
