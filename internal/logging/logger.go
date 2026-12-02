package logging

import (
	"log/slog"
	"os"
	"strings"
	"time"
)

const (
	ServiceName = "sales-scheduler"

	EventConfigInvalid             = "config.invalid"
	EventDatabaseConnected         = "database.connected"
	EventSeedStarted               = "seed.started"
	EventSeedStoresCompleted       = "seed.stores.completed"
	EventSeedTransactionsCompleted = "seed.transactions.completed"
	EventApplicationError          = "application.error"
)

func NewLogger(level string) *slog.Logger {
	var logLevel slog.Level

	switch strings.ToLower(level) {
	case "debug":
		logLevel = slog.LevelDebug
	case "warn":
		logLevel = slog.LevelWarn
	case "error":
		logLevel = slog.LevelError
	default:
		logLevel = slog.LevelInfo
	}

	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: logLevel,

		ReplaceAttr: func(groups []string, attr slog.Attr) slog.Attr {
			switch attr.Key {
			case slog.TimeKey:
				if timestamp, ok := attr.Value.Any().(time.Time); ok {
					attr.Value = slog.StringValue(
						timestamp.UTC().Format("2006-01-02T15:04:05.000Z"),
					)
				}

			case slog.LevelKey:
				attr.Value = slog.StringValue(
					strings.ToUpper(attr.Value.String()),
				)
			}

			return attr
		},
	})

	return slog.New(handler)
}
