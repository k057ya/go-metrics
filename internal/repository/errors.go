package repository

import "errors"

// ErrDBNotConfigured означает, что хранилище не поддерживает проверку соединения с БД.
var ErrDBNotConfigured = errors.New("database storage is not configured")

// NotFoundError сообщает, что в хранилище нет метрики с запрошенным именем.
type NotFoundError struct {
	Err error
}

// Error возвращает сообщение исходной ошибки поиска.
func (nfe *NotFoundError) Error() string {
	return nfe.Err.Error()
}

// Unwrap возвращает исходную ошибку хранилища.
func (nfe *NotFoundError) Unwrap() error {
	return nfe.Err
}

func newNotFoundError(err error) error {
	return &NotFoundError{
		Err: err,
	}
}
