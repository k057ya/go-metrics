package config

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"time"
)

// Clone клонирует значение при инициализации
// чтобы не изменять дефолтные значения и использовать
// их в случае ошибок
func Clone[T any](val *T) *T {
	clone := *val
	return &clone
}

type Server struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

func (s *Server) Address() string {
	return "http://" + s.String()
}

func (s *Server) String() string {
	return net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
}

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

var ServerConfig = &Server{
	Host: "localhost",
	Port: 8080,
}

type Storage struct {
	Restore        bool
	BackupInterval time.Duration
	BackupFilePath string
}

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

type ClientInterval struct {
	Interval time.Duration `json:"interval"`
}

func (c *ClientInterval) String() string {
	return c.Interval.String()
}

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

type Client struct {
	Server         *Server         `json:"server"`
	PollInterval   *ClientInterval `json:"poll_interval"`
	ReportInterval *ClientInterval `json:"report_interval"`
	Signature      *Signature
	WorkerCount    int
}

var (
	DefaultPollInterval   = &ClientInterval{2 * time.Second}
	DefaultReportInterval = &ClientInterval{10 * time.Second}
	DefaultWorkerCount    = 3
)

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

var StorageConfig = Storage{
	Restore:        false,
	BackupInterval: 300 * time.Second,
}

type Database struct {
	Dsn string
}

func (d *Database) String() string {
	return d.Dsn
}

func (d *Database) Set(value string) error {
	d.Dsn = value
	return nil
}

var DatabaseConfig = &Database{}

type Signature struct {
	Key string
}

var SignatureConfig = &Signature{}

type AuditConfig struct {
	File string
	URL  string
}

var Audit = &AuditConfig{}
