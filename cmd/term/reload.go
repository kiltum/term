package main

import (
	"log/slog"
	"time"

	"github.com/kiltum/term/internal/config"
	"github.com/kiltum/term/internal/presentation"
)

// buildPresentation resolves the presentation half of the configuration for a
// live reload. Session/worker settings are not applied here.
func buildPresentation(configPath string, cliFontSize int, theme string) (presentation.Options, error) {
	cfg, err := config.LoadWithTheme(configPath, theme)
	if err != nil {
		return presentation.Options{}, err
	}
	if err := applyCLIFontSize(&cfg, cliFontSize); err != nil {
		return presentation.Options{}, err
	}
	return buildUIOptions(cfg, configPath)
}

// watchPresentation polls the config file and sends settled presentation
// changes. A parse or validation failure leaves the previous settings live and
// is not retried until the file changes again.
func watchPresentation(configPath string, cliFontSize int, theme string, out chan presentation.Options) {
	if config.ResolvePath(configPath) == "" {
		return
	}
	watcher := config.NewPathWatcher(configPath)
	for {
		time.Sleep(time.Second)
		changed, err := watcher.Poll()
		if err != nil {
			slog.Debug("watch config", "err", err)
			continue
		}
		if !changed {
			continue
		}
		cfg, err := config.LoadWithTheme(configPath, theme)
		if err != nil {
			slog.Warn("reload config", "err", err)
			continue
		}
		if err := applyCLIFontSize(&cfg, cliFontSize); err != nil {
			slog.Warn("reload config", "err", err)
			continue
		}
		if !cfg.Reload.Watch {
			continue
		}
		ui, err := buildUIOptions(cfg, configPath)
		if err != nil {
			slog.Warn("reload config", "err", err)
			continue
		}
		select {
		case out <- ui:
		default:
			// Replace a pending update with the newest one.
			select {
			case <-out:
			default:
			}
			select {
			case out <- ui:
			default:
			}
		}
	}
}
