// Package requestbody даёт middleware и обработчикам доступ к одним и тем же байтам запроса.
package requestbody

import (
	"bytes"
	"io"
	"net/http"
)

type buffered struct {
	*bytes.Buffer
	io.Closer
}

func Bytes(r *http.Request) ([]byte, error) {
	if body, ok := r.Body.(*buffered); ok {
		return body.Bytes(), nil
	}
	if r.Body == http.NoBody {
		return nil, nil
	}
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	r.Body = &buffered{bytes.NewBuffer(data), r.Body}
	return data, nil
}
