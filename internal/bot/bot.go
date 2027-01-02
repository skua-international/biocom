package bot

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/skua/biocom/internal/cluster"
	"github.com/skua/biocom/internal/config"
	"github.com/skua/biocom/internal/elephant"
	"github.com/skua/biocom/internal/magpie"
)

// Bot represents the Discord bot instance.
type Bot struct {
	session  *discordgo.Session
	cfg      *config.Config
	cluster  *cluster.Client
	magpie   *magpie.Client   // nil if not set up
	elephant *elephant.Client // nil if not set up
	logger   *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.RWMutex
	commands []*discordgo.ApplicationCommand
}

// New creates a new Bot instance.
func New(cfg *config.Config, k8s *cluster.Client, arma *magpie.Client, servers *elephant.Client, logger *slog.Logger) (*Bot, error) {
	session, err := discordgo.New("Bot " + cfg.DiscordToken)
	if err != nil {
		return nil, fmt.Errorf("failed to create Discord session: %w", err)
	}

	session.Identify.Intents = discordgo.IntentsGuilds | discordgo.IntentsGuildMessages

	bot := &Bot{
		session:  session,
		cfg:      cfg,
		cluster:  k8s,
		magpie:   arma,
		elephant: servers,
		logger:   logger,
	}

	return bot, nil
}

// Start connects to Discord and registers commands.
func (b *Bot) Start(ctx context.Context) error {
	b.ctx, b.cancel = context.WithCancel(ctx)

	b.session.AddHandler(b.onReady)
	b.session.AddHandler(b.onInteraction)

	if err := b.session.Open(); err != nil {
		return fmt.Errorf("failed to open Discord session: %w", err)
	}

	b.logger.Info("Discord session opened")
	if b.elephant != nil && b.cfg.RequestChannel != "" {
		go b.watchRequests(b.session)
	}
	return nil
}

// Stop gracefully shuts down the bot.
func (b *Bot) Stop() error {
	b.logger.Info("Shutting down bot...")

	if b.cancel != nil {
		b.cancel()
	}

	// Unregister commands
	b.mu.RLock()
	commands := b.commands
	b.mu.RUnlock()

	for _, cmd := range commands {
		if err := b.session.ApplicationCommandDelete(b.session.State.User.ID, b.cfg.GuildID, cmd.ID); err != nil {
			b.logger.Warn("Failed to delete command", "command", cmd.Name, "error", err)
		}
	}

	return b.session.Close()
}

// onReady handles the ready event from Discord.
func (b *Bot) onReady(s *discordgo.Session, r *discordgo.Ready) {
	b.logger.Info("BIOCOM attached",
		"user", r.User.Username,
		"userID", r.User.ID,
	)

	// Set presence
	if err := s.UpdateStatusComplex(discordgo.UpdateStatusData{
		Status: string(discordgo.StatusDoNotDisturb),
		Activities: []*discordgo.Activity{
			{
				Name: "CLCTR MULTITHREAD PROCESSOR ACTIVATED",
				Type: discordgo.ActivityTypeGame,
			},
		},
	}); err != nil {
		b.logger.Warn("Failed to update presence", "error", err)
	}

	// Register slash commands
	if err := b.registerCommands(); err != nil {
		b.logger.Error("Failed to register commands", "error", err)
	}
}

// registerCommands registers all slash commands with Discord.
func (b *Bot) registerCommands() error {
	commands := b.getCommandDefinitions()

	registered, err := b.session.ApplicationCommandBulkOverwrite(
		b.session.State.User.ID,
		b.cfg.GuildID,
		commands,
	)
	if err != nil {
		return fmt.Errorf("failed to register commands: %w", err)
	}

	b.mu.Lock()
	b.commands = registered
	b.mu.Unlock()

	b.logger.Info("Commands registered", "count", len(registered))
	return nil
}

// onInteraction handles incoming interactions (slash commands, autocomplete, etc).
func (b *Bot) onInteraction(s *discordgo.Session, i *discordgo.InteractionCreate) {
	switch i.Type {
	case discordgo.InteractionApplicationCommand:
		data := i.ApplicationCommandData()

		ctx, cancel := context.WithTimeout(b.ctx, 3*time.Minute) // a mission can be large
		defer cancel()

		handlers := map[string]func(context.Context, *discordgo.Session, *discordgo.InteractionCreate){
			"ping":           b.handlePing,
			"is_the_box_up":  b.handleIsTheBoxUp,
			"intercept":      b.handleIntercept,
			"upload_mission": b.handleUploadMission,
			"upload_preset":  b.handleUploadPreset,
			"containers":     b.handleContainers,
			"logs":           b.handleLogs,
			"server":         b.handleServer,
		}

		if handler, ok := handlers[data.Name]; ok {
			handler(ctx, s, i)
		} else {
			b.logger.Warn("Unknown command", "name", data.Name)
		}

	case discordgo.InteractionMessageComponent:
		if strings.HasPrefix(i.MessageComponentData().CustomID, serverButton) {
			ctx, cancel := context.WithTimeout(b.ctx, time.Minute)
			defer cancel()
			b.handleServerButton(ctx, s, i)
		} else if strings.HasPrefix(i.MessageComponentData().CustomID, requestButton) {
			ctx, cancel := context.WithTimeout(b.ctx, time.Minute)
			defer cancel()
			b.handleRequestButton(ctx, s, i)
		}

	case discordgo.InteractionModalSubmit:
		if strings.HasPrefix(i.ModalSubmitData().CustomID, requestButton) {
			ctx, cancel := context.WithTimeout(b.ctx, time.Minute)
			defer cancel()
			b.handleRequestForm(ctx, s, i)
		}

	case discordgo.InteractionApplicationCommandAutocomplete:
		b.handleAutocomplete(s, i)
	}
}

// Session returns the underlying Discord session for testing.
func (b *Bot) Session() *discordgo.Session {
	return b.session
}
