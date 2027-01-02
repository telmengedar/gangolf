package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/core"
	"github.com/telmengedar/gangolf/ai-core/internal/messages"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

func logStartup(log *slog.Logger, cfg config) {
	mode := "legacy"
	if cfg.processID > 0 {
		mode = "workflow"
	}
	log.Info("starting", "set", cfg.set, "defaulted", cfg.defaulted, "channels", len(cfg.channels), "routed", cfg.routed(), "memoryEnabled", cfg.processID == 0 || len(cfg.thoughtProcesses) > 0, "processorMode", mode, "processID", cfg.processID, "thoughtChannels", len(cfg.thoughtProcesses), "recallChannels", len(cfg.recallProcesses), "memoryChatProcessID", cfg.memoryChatID)
	if cfg.processID == 0 {
		return
	}
	for _, key := range cfg.channels {
		if id, ok := cfg.thoughtProcesses[key]; ok {
			log.Info("thought review on", "service", key.Service, "channel", key.Channel, "thoughtProcessID", id)
		} else {
			log.Info("thought review off", "service", key.Service, "channel", key.Channel)
		}
		if id, ok := cfg.recallProcesses[key]; ok {
			log.Info("recall on", "service", key.Service, "channel", key.Channel, "recallProcessID", id)
		}
	}
}

func run(ctx context.Context, lookup func(string) (string, bool), log *slog.Logger) error {
	cfg, err := loadConfig(lookup)
	if err != nil {
		return err
	}
	logStartup(log, cfg)

	messageClient := messages.New(cfg.apiURL, cfg.apiKey, cfg.twitchBotUserID, cfg.channels, nil, log)
	processorClient, reviewers := processors(cfg)
	sheetReaders, memoryRunner := sheets(cfg)
	core.New(core.Config{
		MemoryReviewers: reviewers,
		SheetReaders:    sheetReaders,
		MemoryRunner:    memoryRunner,
		Routes:          cfg.routes,
		MinWords:        cfg.minWords,
		BotName:         cfg.botName,
	}, messageClient, processorClient, log, time.Now).Run(ctx)
	return nil
}

func processors(cfg config) (core.Runner, map[window.Key]core.MemoryReviewer) {
	reviewers := make(map[window.Key]core.MemoryReviewer)
	if cfg.processID > 0 {
		for key, id := range cfg.thoughtProcesses {
			reviewers[key] = processor.NewThoughtProcess(cfg.processorURL, id, cfg.model, nil)
		}
		return processor.NewProcess(cfg.processorURL, cfg.processID, cfg.model, nil), reviewers
	}
	memory := processor.New(cfg.processorURL, cfg.subject, cfg.memoryConfig, cfg.model, &http.Client{Timeout: processor.MemoryReviewTimeout})
	for _, key := range cfg.channels {
		reviewers[key] = memory
	}
	return processor.New(cfg.processorURL, cfg.subject, cfg.processorConfig, cfg.model, nil), reviewers
}

func sheets(cfg config) (map[window.Key]core.SheetReader, core.Runner) {
	if cfg.memoryChatID == 0 {
		return nil, nil
	}
	readers := make(map[window.Key]core.SheetReader)
	for key, id := range cfg.recallProcesses {
		readers[key] = processor.NewSheetProcess(cfg.processorURL, id, cfg.model, nil)
	}
	return readers, processor.NewProcess(cfg.processorURL, cfg.memoryChatID, cfg.model, nil)
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.LookupEnv, log); err != nil {
		log.Error("invalid configuration", "error", err.Error())
		os.Exit(1)
	}
	log.Info("stopped")
}
