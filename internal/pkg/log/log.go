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

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
)

const (
	formatJSON = "json"
	formatText = "text"

	outputStdout = "stdout"
	outputStderr = "stderr"
	outputFile   = "file"
)

// New 创建原生 Logger，不设置进程默认 Logger，并返回文件输出的关闭函数。
// 文件在首次写入时打开；关闭函数不关闭标准流，也不等待后台压缩和清理完成。
func New(config *pkgconf.Log) (*slog.Logger, func() error, error) {
	return newLogger(config, os.Stdout, os.Stderr)
}

func newLogger(config *pkgconf.Log, stdout, stderr io.Writer) (*slog.Logger, func() error, error) {
	var level slog.Level
	if rawLevel := config.GetLevel(); rawLevel != "" {
		if err := level.UnmarshalText([]byte(rawLevel)); err != nil {
			return nil, nil, fmt.Errorf("parse log level: %w", err)
		}
	}

	format := config.GetFormat()
	if format != "" && format != formatJSON && format != formatText {
		return nil, nil, fmt.Errorf("unsupported log format %q", format)
	}

	outputs := config.GetOutputs()
	if len(outputs) == 0 {
		outputs = []string{outputStdout}
	}

	fileConfig := config.GetFile()
	options := &slog.HandlerOptions{Level: level, AddSource: config.GetAddSource()}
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
			filePath := fileConfig.GetPath()
			if filePath == "" {
				return nil, nil, errors.New("log file path is required")
			}

			if fileConfig.GetMaxSizeMb() < 0 || fileConfig.GetMaxBackups() < 0 || fileConfig.GetMaxAgeDays() < 0 {
				return nil, nil, errors.New("log file rotation limits must not be negative")
			}

			// lumberjack 打开已有路径失败后可能轮转，避免把目录等非普通文件移走。
			info, err := os.Stat(filePath)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, nil, fmt.Errorf("inspect log file path: %w", err)
			}

			if err == nil && !info.Mode().IsRegular() {
				return nil, nil, fmt.Errorf("log file path %q must name a regular file", filePath)
			}

			// 这里只组装 Writer；后续配置失败时尚未打开文件或启动后台清理。
			file := &lumberjack.Logger{
				Filename:   filePath,
				MaxSize:    int(fileConfig.GetMaxSizeMb()),
				MaxBackups: int(fileConfig.GetMaxBackups()),
				MaxAge:     int(fileConfig.GetMaxAgeDays()),
				Compress:   fileConfig.GetCompress(),
			}
			writer = file
			closeOutput = file.Close
		default:
			return nil, nil, fmt.Errorf("unsupported log output %q", output)
		}

		if format == formatText {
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
