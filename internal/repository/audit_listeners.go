package repository

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"
)

// FileAuditListener дописывает события аудита в файл по одному JSON-объекту на строку.
type FileAuditListener struct {
	file *os.File
	mu   sync.Mutex
}

// NewFileAuditListener создаёт подписчика, который открывает path при записи события.
// требуется закрытие [FileAuditListener.Close].
func NewFileAuditListener(path string) (*FileAuditListener, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open audit file: %w", err)
	}
	return &FileAuditListener{file: file}, nil
}

// Close дожидается окончания текущей записи и закрывает файл аудита.
func (l *FileAuditListener) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.file.Close()
}

// WriteEvent добавляет событие отдельной строкой в конец файла.
func (l *FileAuditListener) WriteEvent(event AuditEvent) error {
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	// У существующего файла последняя строка может быть без перевода строки.
	info, err := l.file.Stat()
	if err != nil {
		return err
	}
	if info.Size() > 0 {
		var last [1]byte
		if _, err := l.file.ReadAt(last[:], info.Size()-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			data = append([]byte{'\n'}, data...)
		}
	}

	_, err = l.file.Write(append(data, '\n'))
	return err
}

// HTTPAuditListener отправляет события аудита в формате JSON по HTTP.
type HTTPAuditListener struct {
	url    string
	client *http.Client
}

// NewHTTPAuditListener проверяет полный HTTP(S) URL получателя и создаёт
// подписчика с таймаутом 10 секунд. Клиент не следует перенаправлениям.
func NewHTTPAuditListener(rawURL string) (*HTTPAuditListener, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, errors.New("audit URL must be an absolute HTTP or HTTPS URL with a host")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return nil, errors.New("audit URL port must be between 1 and 65535")
		}
	}

	return &HTTPAuditListener{
		url: rawURL,
		client: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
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
