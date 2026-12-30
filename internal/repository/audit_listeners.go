package repository

import (
	"bytes"
	"context"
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

	"github.com/k057ya/go-metrics/internal/errorshandler"
)

// FileAuditListener дописывает события аудита в файл по одному JSON-объекту на строку.
type FileAuditListener struct {
	file *os.File
	mu   sync.Mutex
}

// NewFileAuditListener открывает файл для добавления событий. После остановки
// доставки закройте файл методом [FileAuditListener.Close].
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
func (l *FileAuditListener) WriteEvent(ctx context.Context, event AuditEvent) error {
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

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
// подписчика. Клиент не следует перенаправлениям.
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
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

type auditHTTPStatusError int

func (status auditHTTPStatusError) Error() string {
	return fmt.Sprintf("audit receiver returned %d %s", status, http.StatusText(int(status)))
}

func classifyAuditResponse(err error) errorshandler.Classification {
	var status auditHTTPStatusError
	if !errors.As(err, &status) {
		return errorshandler.NotApplicable
	}
	if status == http.StatusTooManyRequests || (status >= 500 && status < 600) {
		return errorshandler.Retriable
	}
	return errorshandler.NonRetriable
}

// WriteEvent отправляет событие методом POST. При временной сетевой ошибке,
// 429 или 5xx допускается до трёх повторов в пределах общего таймаута 10 секунд.
// При потере ответа получатель может получить одно и то же событие повторно.
func (l *HTTPAuditListener) WriteEvent(ctx context.Context, event AuditEvent) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}

	delays := []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second}
	return errorshandler.WithRetry(ctx, func() error {
		return l.post(ctx, data)
	}, []errorshandler.Classifier{
		errorshandler.NewNetworkErrorClassifier(),
		errorshandler.NewBaseClassifier(classifyAuditResponse),
	}, delays, len(delays))
}

func (l *HTTPAuditListener) post(ctx context.Context, data []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := l.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return auditHTTPStatusError(resp.StatusCode)
	}
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}
