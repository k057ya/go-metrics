// Package config задаёт настройки сервера и агента и разбирает значения
// параметров командной строки и переменных окружения.
package config

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"time"
)

// Clone возвращает указатель на поверхностную копию значения по адресу val.
func Clone[T any](val *T) *T {
	clone := *val
	return &clone
}

// Server задаёт имя хоста и порт HTTP-сервера метрик.
type Server struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

// Address возвращает базовый URL сервера со схемой http.
func (s *Server) Address() string {
	return "http://" + s.String()
}

// String возвращает адрес для прослушивания в формате host:port.
func (s *Server) String() string {
	return net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
}

// Set разбирает адрес вида host:port и сохраняет хост и числовой порт.
func (s *Server) Set(value string) error {
	hp := strings.Split(value, ":")
	if len(hp) != 2 {
		return errors.New("need address in a form host:port")
	}
	port, err := strconv.Atoi(hp[1])
	if err != nil {
		return err
	}
	s.Host = hp[0]
	s.Port = port
	return nil
}

// ServerConfig задаёт адрес, на котором сервер принимает запросы.
var ServerConfig = &Server{
	Host: "localhost",
	Port: 8080,
}

// Storage задаёт путь и периодичность записи резервных копий хранилища
// в памяти. Restore включает загрузку копии при запуске.
type Storage struct {
	Restore        bool
	BackupInterval time.Duration
	BackupFilePath string
}

// SetBackupInterval принимает целое неотрицательное число секунд.
// Ноль включает синхронное сохранение после каждого обновления.
func (s *Storage) SetBackupInterval(value string) error {
	seconds, err := strconv.Atoi(value)
	if err != nil {
		return err
	}

	if seconds < 0 {
		return errors.New("invalid backup interval")
	}
	s.BackupInterval = time.Duration(seconds) * time.Second
	return nil
}

// ClientInterval задаёт период сбора или отправки метрик агентом.
type ClientInterval struct {
	Interval time.Duration `json:"interval"`
}

// String возвращает длительность интервала с единицами времени.
func (c *ClientInterval) String() string {
	return c.Interval.String()
}

// Set устанавливает интервал из целого положительного числа секунд.
func (c *ClientInterval) Set(value string) error {
	seconds, err := strconv.Atoi(value)
	if err != nil {
		return err
	}
	if seconds <= 0 {
		return errors.New("invalid client interval")
	}
	c.Interval = time.Duration(seconds) * time.Second
	return nil
}

// Client объединяет настройки подключения агента к серверу, сбора метрик
// и параллельной отправки пакетов.
type Client struct {
	Server         *Server         `json:"server"`
	PollInterval   *ClientInterval `json:"poll_interval"`
	ReportInterval *ClientInterval `json:"report_interval"`
	Signature      *Signature
	WorkerCount    int
}

var (
	// DefaultPollInterval задаёт период сбора метрик по умолчанию.
	DefaultPollInterval = &ClientInterval{2 * time.Second}
	// DefaultReportInterval задаёт период отправки метрик по умолчанию.
	DefaultReportInterval = &ClientInterval{10 * time.Second}
	// DefaultWorkerCount задаёт число параллельных отправителей по умолчанию.
	DefaultWorkerCount = 3
)

// ClientConfig содержит текущие настройки агента.
var ClientConfig = Client{
	Server: &Server{
		Host: "localhost",
		Port: 8080,
	},
	PollInterval:   Clone(DefaultPollInterval),
	ReportInterval: Clone(DefaultReportInterval),
	Signature:      SignatureConfig,
	WorkerCount:    DefaultWorkerCount,
}

// StorageConfig содержит настройки резервного копирования на сервере.
var StorageConfig = Storage{
	Restore:        false,
	BackupInterval: 300 * time.Second,
}

// Database хранит строку подключения к PostgreSQL.
type Database struct {
	Dsn string
}

// String возвращает полную строку подключения, включая учётные данные.
func (d *Database) String() string {
	return d.Dsn
}

// Set сохраняет строку подключения без проверки доступности базы данных.
func (d *Database) Set(value string) error {
	d.Dsn = value
	return nil
}

// DatabaseConfig задаёт подключение сервера к PostgreSQL.
// При пустой строке подключения сервер использует хранилище в памяти.
var DatabaseConfig = &Database{}

// Signature хранит общий ключ HMAC-SHA256 для запросов и ответов.
type Signature struct {
	Key string
}

// SignatureConfig задаёт ключ подписи. Пустой ключ отключает подпись.
var SignatureConfig = &Signature{}

// AuditConfig задаёт путь к файлу и URL получателя событий аудита.
// Каждый из двух способов доставки включается независимо.
type AuditConfig struct {
	File string
	URL  string
}

// Audit содержит настройки аудита обновлений метрик на сервере.
var Audit = &AuditConfig{}
