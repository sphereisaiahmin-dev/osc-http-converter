package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	loggingDestConsole  = "console"
	loggingDestFile     = "file"
	loggingDestDatabase = "database"
)

type EventType string

const (
	eventOSCReceived EventType = "osc_received"
	eventHTTPSuccess EventType = "http_success"
	eventHTTPFailure EventType = "http_failure"
)

type LogEntry struct {
	Timestamp    time.Time `json:"timestamp"`
	Event        EventType `json:"event"`
	OSCAddress   string    `json:"osc_address,omitempty"`
	OSCArguments []string  `json:"osc_arguments,omitempty"`
	HTTPMethod   string    `json:"http_method,omitempty"`
	HTTPURL      string    `json:"http_url,omitempty"`
	HTTPStatus   string    `json:"http_status,omitempty"`
	Error        string    `json:"error,omitempty"`
}

type EventLogger interface {
	Log(entry LogEntry) error
	Close() error
}

func NewEventLogger(cfg *LoggingConfig) (EventLogger, error) {
	destination := loggingDestConsole
	if cfg != nil && cfg.Destination != "" {
		destination = strings.ToLower(cfg.Destination)
	}

	switch destination {
	case loggingDestConsole:
		return &consoleLogger{logger: log.New(os.Stdout, "", 0)}, nil
	case loggingDestFile:
		if cfg == nil || cfg.FilePath == "" {
			return nil, fmt.Errorf("logging.file_path must be provided when destination is %q", loggingDestFile)
		}
		return newFileLogger(cfg.FilePath)
	case loggingDestDatabase:
		if cfg == nil || cfg.DatabasePath == "" {
			return nil, fmt.Errorf("logging.database_path must be provided when destination is %q", loggingDestDatabase)
		}
		return newDatabaseLogger(cfg.DatabasePath)
	default:
		return nil, fmt.Errorf("unsupported logging destination %q", destination)
	}
}

type consoleLogger struct {
	logger *log.Logger
}

func (c *consoleLogger) Log(entry LogEntry) error {
	payload, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	c.logger.Printf("%s", payload)
	return nil
}

func (c *consoleLogger) Close() error {
	return nil
}

type fileLogger struct {
	mu   sync.Mutex
	file *os.File
}

func newFileLogger(path string) (*fileLogger, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create log directory: %w", err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open log file: %w", err)
	}
	return &fileLogger{file: file}, nil
}

func (f *fileLogger) Log(entry LogEntry) error {
	payload, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.file.Write(append(payload, '\n')); err != nil {
		return err
	}
	return nil
}

func (f *fileLogger) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.file.Close()
}

type databaseLogger struct {
	db *sql.DB
}

func newDatabaseLogger(path string) (*databaseLogger, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite database: %w", err)
	}
	if err := initializeSchema(db); err != nil {
		db.Close()
		return nil, err
	}
	return &databaseLogger{db: db}, nil
}

func initializeSchema(db *sql.DB) error {
	const schema = `CREATE TABLE IF NOT EXISTS osc_logs (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        timestamp TEXT NOT NULL,
        event TEXT NOT NULL,
        osc_address TEXT,
        osc_arguments TEXT,
        http_method TEXT,
        http_url TEXT,
        http_status TEXT,
        error TEXT
)`
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("initialize logging schema: %w", err)
	}
	return nil
}

func (d *databaseLogger) Log(entry LogEntry) error {
	argsJSON, err := json.Marshal(entry.OSCArguments)
	if err != nil {
		return err
	}
	_, err = d.db.Exec(
		`INSERT INTO osc_logs (timestamp, event, osc_address, osc_arguments, http_method, http_url, http_status, error) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.Timestamp.UTC().Format(time.RFC3339Nano),
		string(entry.Event),
		nullIfEmpty(entry.OSCAddress),
		string(argsJSON),
		nullIfEmpty(entry.HTTPMethod),
		nullIfEmpty(entry.HTTPURL),
		nullIfEmpty(entry.HTTPStatus),
		nullIfEmpty(entry.Error),
	)
	if err != nil {
		return fmt.Errorf("insert log entry: %w", err)
	}
	return nil
}

func (d *databaseLogger) Close() error {
	return d.db.Close()
}

func nullIfEmpty(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}
