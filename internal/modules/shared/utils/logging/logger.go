// Package logging provides the project-wide structured logger.
package logging

import (
	"fmt"
	"os"
	"sync"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// Logger is a singleton wrapper around the zap logger.
type Logger struct {
	zapLogger *zap.Logger
}

var (
	instance *Logger
	once     sync.Once
)

// Options holds the logger configuration.
type Options struct {
	// Level is the minimum enabled log level.
	Level domainConstants.LogLevel

	// Format is the output encoding.
	Format domainConstants.LogFormat

	// StderrOnly routes every entry to stderr so stdout stays machine-readable.
	StderrOnly bool
}

// Configure initializes the singleton logger with the requested options.
// It must be called before the first GetLogger call.
func Configure(options Options) error {
	zapLevel, err := parseLevel(options.Level)
	if err != nil {
		return err
	}
	encoder, err := newEncoder(options.Format)
	if err != nil {
		return err
	}

	initialized := false
	once.Do(func() {
		instance = &Logger{zapLogger: buildLogger(loggerBuildArgs{
			Level:      zapLevel,
			Encoder:    encoder,
			StderrOnly: options.StderrOnly,
		})}
		initialized = true
	})
	if !initialized {
		return fmt.Errorf("logger is already initialized")
	}

	return nil
}

// GetLogger returns the singleton logger, creating a default logger on first use.
func GetLogger() *Logger {
	once.Do(func() {
		encoder, err := newEncoder(domainConstants.LogFormatJSON)
		if err != nil {
			panic("failed to initialize logger: " + err.Error())
		}
		instance = &Logger{zapLogger: buildLogger(loggerBuildArgs{
			Level:   zapcore.InfoLevel,
			Encoder: encoder,
		})}
	})

	return instance
}

// ResetForTests resets the singleton logger so tests can reconfigure it.
func ResetForTests() {
	instance = nil
	once = sync.Once{}
}

// loggerBuildArgs holds the inputs for buildLogger.
type loggerBuildArgs struct {
	Level      zapcore.Level
	Encoder    zapcore.Encoder
	StderrOnly bool
}

// buildLogger routes non-error entries to stdout and error entries to stderr
// unless every entry must go to stderr.
func buildLogger(args loggerBuildArgs) *zap.Logger {
	level := args.Level
	encoder := args.Encoder

	var core zapcore.Core
	if args.StderrOnly {
		core = zapcore.NewCore(
			encoder,
			zapcore.Lock(os.Stderr),
			zap.LevelEnablerFunc(func(candidate zapcore.Level) bool {
				return candidate >= level
			}),
		)
	} else {
		standardLevel := zap.LevelEnablerFunc(func(candidate zapcore.Level) bool {
			return candidate >= level && candidate < zapcore.ErrorLevel
		})
		errorLevel := zap.LevelEnablerFunc(func(candidate zapcore.Level) bool {
			return candidate >= level && candidate >= zapcore.ErrorLevel
		})
		core = zapcore.NewTee(
			zapcore.NewCore(encoder, zapcore.Lock(os.Stdout), standardLevel),
			zapcore.NewCore(encoder, zapcore.Lock(os.Stderr), errorLevel),
		)
	}

	return zap.New(
		core,
		zap.AddCaller(),
		zap.AddCallerSkip(1),
		zap.AddStacktrace(zapcore.ErrorLevel),
	)
}

// parseLevel maps a configuration string to a zap level.
func parseLevel(level domainConstants.LogLevel) (zapcore.Level, error) {
	switch level {
	case domainConstants.LogLevelDebug:
		return zapcore.DebugLevel, nil
	case domainConstants.LogLevelInfo:
		return zapcore.InfoLevel, nil
	case domainConstants.LogLevelWarn:
		return zapcore.WarnLevel, nil
	case domainConstants.LogLevelError:
		return zapcore.ErrorLevel, nil
	default:
		return zapcore.InfoLevel, fmt.Errorf("unsupported log level %q", level)
	}
}

// newEncoder builds the configured encoder.
func newEncoder(format domainConstants.LogFormat) (zapcore.Encoder, error) {
	switch format {
	case domainConstants.LogFormatJSON:
		return zapcore.NewJSONEncoder(newEncoderConfig()), nil
	case domainConstants.LogFormatText:
		return zapcore.NewConsoleEncoder(newEncoderConfig()), nil
	default:
		return nil, fmt.Errorf("unsupported log format %q", format)
	}
}

// newEncoderConfig returns the project's stable log field layout.
func newEncoderConfig() zapcore.EncoderConfig {
	return zapcore.EncoderConfig{
		TimeKey:        "timestamp",
		LevelKey:       "level",
		NameKey:        "logger",
		CallerKey:      "caller",
		FunctionKey:    zapcore.OmitKey,
		MessageKey:     "message",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.LowercaseLevelEncoder,
		EncodeTime:     zapcore.ISO8601TimeEncoder,
		EncodeDuration: zapcore.SecondsDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	}
}

// Info logs a message at info level.
func (l *Logger) Info(msg string, fields ...zap.Field) {
	l.zapLogger.Info(msg, fields...)
}

// Debug logs a message at debug level.
func (l *Logger) Debug(msg string, fields ...zap.Field) {
	l.zapLogger.Debug(msg, fields...)
}

// Warn logs a message at warn level.
func (l *Logger) Warn(msg string, fields ...zap.Field) {
	l.zapLogger.Warn(msg, fields...)
}

// Error logs a message at error level.
func (l *Logger) Error(msg string, fields ...zap.Field) {
	l.zapLogger.Error(msg, fields...)
}

// Fatal logs a message at fatal level and exits the process.
func (l *Logger) Fatal(msg string, fields ...zap.Field) {
	l.zapLogger.Fatal(msg, fields...)
}

// WithField returns a logger with one additional field.
func (l *Logger) WithField(key string, value any) *Logger {
	return &Logger{zapLogger: l.zapLogger.With(zap.Any(key, value))}
}

// WithFields returns a logger with multiple additional fields.
func (l *Logger) WithFields(fields map[string]any) *Logger {
	zapFields := make([]zap.Field, 0, len(fields))
	for key, value := range fields {
		zapFields = append(zapFields, zap.Any(key, value))
	}

	return &Logger{zapLogger: l.zapLogger.With(zapFields...)}
}

// WithError returns a logger with an error field.
func (l *Logger) WithError(err error) *Logger {
	return &Logger{zapLogger: l.zapLogger.With(zap.Error(err))}
}

// Close flushes buffered log entries.
func (l *Logger) Close() error {
	return l.zapLogger.Sync()
}
