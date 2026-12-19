// Package log 配置普通服务的原生 slog 输出及轮转文件，不替换日志调用 API。
package log

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"

	"gopkg.in/natefinch/lumberjack.v2"
)

const (
	formatJSON = "json"
	formatText = "text"

	outputStdout = "stdout"
	outputStderr = "stderr"
	outputFile   = "file"
)

// Config 配置启动时固定的原生 slog 输出，不包含请求日志。
type Config struct {
	Level     string      `json:"level,omitempty"`
	Format    string      `json:"format,omitempty"`
	Outputs   []string    `json:"outputs,omitempty"`
	AddSource bool        `json:"addSource,omitempty"`
	File      *FileConfig `json:"file,omitempty"`
}

// FileConfig 配置一个进程独占的轮转文件，路径相对进程工作目录解析。
type FileConfig struct {
	Path       string `json:"path,omitempty"`
	MaxSizeMB  int    `json:"maxSizeMB,omitempty"`
	MaxBackups int    `json:"maxBackups,omitempty"`
	MaxAgeDays int    `json:"maxAgeDays,omitempty"`
	Compress   bool   `json:"compress,omitempty"`
}

// New 创建原生 Logger，不设置进程默认 Logger，并返回文件输出的关闭函数。
// 文件在首次写入时打开；关闭函数不关闭标准流，也不等待后台压缩和清理完成。
func New(config Config) (*slog.Logger, func() error, error) {
	return newLogger(config, os.Stdout, os.Stderr)
}

func newLogger(config Config, stdout, stderr io.Writer) (*slog.Logger, func() error, error) {
	var level slog.Level
	if config.Level != "" {
		if err := level.UnmarshalText([]byte(config.Level)); err != nil {
			return nil, nil, fmt.Errorf("parse log level: %w", err)
		}
	}

	if config.Format != "" && config.Format != formatJSON && config.Format != formatText {
		return nil, nil, fmt.Errorf("unsupported log format %q", config.Format)
	}

	outputs := config.Outputs
	if len(outputs) == 0 {
		outputs = []string{outputStdout}
	}

	options := &slog.HandlerOptions{Level: level, AddSource: config.AddSource}
	handlers := make([]slog.Handler, 0, len(outputs))
	closeOutput := func() error { return nil }
	for i, output := range outputs {
		if slices.Contains(outputs[:i], output) {
			return nil, nil, fmt.Errorf("duplicate log output %q", output)
		}

		var writer io.Writer

		switch output {
		case outputStdout:
			writer = stdout
		case outputStderr:
			writer = stderr
		case outputFile:
			file, err := buildFileWriter(config.File)
			if err != nil {
				return nil, nil, err
			}

			writer = file
			closeOutput = file.Close
		default:
			return nil, nil, fmt.Errorf("unsupported log output %q", output)
		}

		if config.Format == formatText {
			handlers = append(handlers, slog.NewTextHandler(writer, options))
		} else {
			handlers = append(handlers, slog.NewJSONHandler(writer, options))
		}
	}

	if len(handlers) == 1 {
		return slog.New(handlers[0]), closeOutput, nil
	}

	return slog.New(slog.NewMultiHandler(handlers...)), closeOutput, nil
}

func buildFileWriter(fileConfig *FileConfig) (*lumberjack.Logger, error) {
	if fileConfig == nil || fileConfig.Path == "" {
		return nil, errors.New("log file path is required")
	}

	if fileConfig.MaxSizeMB < 0 || fileConfig.MaxBackups < 0 || fileConfig.MaxAgeDays < 0 {
		return nil, errors.New("log file rotation limits must not be negative")
	}

	// lumberjack 打开已有路径失败后可能轮转，避免把目录等非普通文件移走。
	info, err := os.Stat(fileConfig.Path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("inspect log file path: %w", err)
	}

	if err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("log file path %q must name a regular file", fileConfig.Path)
	}

	return &lumberjack.Logger{
		Filename:   fileConfig.Path,
		MaxSize:    fileConfig.MaxSizeMB,
		MaxBackups: fileConfig.MaxBackups,
		MaxAge:     fileConfig.MaxAgeDays,
		Compress:   fileConfig.Compress,
	}, nil
}
