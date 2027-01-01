package bot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/skua/biocom/internal/cluster"
)

var safeFilenameRegex = regexp.MustCompile(`[^A-Za-z0-9 ._-]`)

// getCommandDefinitions returns all slash command definitions.
func (b *Bot) getCommandDefinitions() []*discordgo.ApplicationCommand {
	return []*discordgo.ApplicationCommand{
		{
			Name:        "ping",
			Description: "Check if BIOCOM is alive",
		},
		{
			Name:        "intercept",
			Description: "Intercept communication",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "message",
					Description: "Post a message to the specified channel or thread",
					Required:    true,
				},
				{
					Type:        discordgo.ApplicationCommandOptionChannel,
					Name:        "channel",
					Description: "Optional channel or thread (defaults to current)",
					Required:    false,
				},
			},
		},
		{
			Name:        "upload_mission",
			Description: "Upload a mission (.pbo)",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionAttachment,
					Name:        "file",
					Description: "Mission file (.pbo)",
					Required:    true,
				},
			},
		},
		{
			Name:        "upload_preset",
			Description: "Upload a preset (.html)",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionAttachment,
					Name:        "file",
					Description: "Preset file (.html)",
					Required:    true,
				},
			},
		},
		{
			Name:        "is_the_box_up",
			Description: "Is the box up?",
		},
		{
			Name:        "containers",
			Description: "List game servers and services, and how they are doing",
		},
		serverCommand(),
		{
			Name:        "logs",
			Description: "Pull the log of a server or service",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:         discordgo.ApplicationCommandOptionString,
					Name:         "container",
					Description:  "Server or service",
					Required:     true,
					Autocomplete: true,
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "filter",
					Description: "Regex filter (queries all lines, returns matches)",
					Required:    false,
				},
			},
		},
	}
}

// sanitizeFilename cleans a filename for safe storage.
func sanitizeFilename(raw string) string {
	decoded, err := url.QueryUnescape(raw)
	if err != nil {
		decoded = raw
	}

	decoded = filepath.Base(decoded)
	sanitized := safeFilenameRegex.ReplaceAllString(decoded, "")
	return strings.TrimSpace(sanitized)
}

// hasAnyRoleID checks if a member holds any of the given role IDs.
func hasAnyRoleID(member *discordgo.Member, roleIDs []string) bool {
	if member == nil || len(roleIDs) == 0 {
		return false
	}
	for _, memberRole := range member.Roles {
		for _, allowed := range roleIDs {
			if memberRole == allowed {
				return true
			}
		}
	}
	return false
}

// respondEphemeral sends an ephemeral response.
func respondEphemeral(s *discordgo.Session, i *discordgo.InteractionCreate, content string) {
	s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: content,
			Flags:   discordgo.MessageFlagsEphemeral,
		},
	})
}

// deferEphemeral defers the response as ephemeral.
func deferEphemeral(s *discordgo.Session, i *discordgo.InteractionCreate) {
	s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Flags: discordgo.MessageFlagsEphemeral,
		},
	})
}

// followupEphemeral edits the deferred response with content.
func followupEphemeral(s *discordgo.Session, i *discordgo.InteractionCreate, content string) {
	s.InteractionResponseEdit(i.Interaction, &discordgo.WebhookEdit{
		Content: &content,
	})
}

// handlePing handles the /ping command.
func (b *Bot) handlePing(_ context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	respondEphemeral(s, i, "BIOCOM: STATUS OPERATIONAL. GLOBAL LOOP.")
}

// handleIsTheBoxUp handles the /is_the_box_up command.
func (b *Bot) handleIsTheBoxUp(_ context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	quote := boxQuotes[rand.IntN(len(boxQuotes))]
	s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: fmt.Sprintf("<@%s> BIOCOM: %s", i.Member.User.ID, quote),
			Files: []*discordgo.File{
				{
					Name:        "is_the_box_up.png",
					ContentType: "image/png",
					Reader:      bytes.NewReader(isTheBoxUpPNG),
				},
			},
		},
	})
}

// handleIntercept handles the /intercept command.
func (b *Bot) handleIntercept(_ context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	deferEphemeral(s, i)

	data := i.ApplicationCommandData()

	var message string
	var channelID string

	for _, opt := range data.Options {
		switch opt.Name {
		case "message":
			message = opt.StringValue()
		case "channel":
			channelID = opt.ChannelValue(s).ID
		}
	}

	if channelID == "" {
		channelID = i.ChannelID
	}

	if !hasAnyRoleID(i.Member, b.cfg.Roles().Zeus) {
		followupEphemeral(s, i, MsgUnauthorized)
		return
	}

	_, err := s.ChannelMessageSend(channelID, message)
	if err != nil {
		b.logger.Error("Failed to send intercept message", "error", err, "channelID", channelID)
		followupEphemeral(s, i, "BIOCOM: CANNOT TRANSMIT TO TARGET.")
		return
	}

	followupEphemeral(s, i, "BIOCOM: MESSAGE SENT.")
}

// uploadParams describes one kind of file upload.
type uploadParams struct {
	extension string // e.g. ".pbo", ".html"
	directory string // save directory path
	noun      string // e.g. "MISSION", "PRESET"
	logLabel  string // e.g. "Mission upload"
	// Hands the saved file to magpie, and says what came of it. nil if magpie is not set up.
	deliver func(ctx context.Context, i *discordgo.InteractionCreate, name string, content []byte) string
}

// handleUpload is the shared implementation for file upload commands.
func (b *Bot) handleUpload(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate, p uploadParams) {
	deferEphemeral(s, i)

	if !hasAnyRoleID(i.Member, b.cfg.Roles().Zeus) {
		followupEphemeral(s, i, MsgUnauthorized)
		return
	}

	data := i.ApplicationCommandData()

	var attachmentID string
	for _, opt := range data.Options {
		if opt.Name == "file" {
			attachmentID = opt.Value.(string)
		}
	}

	attachment, ok := data.Resolved.Attachments[attachmentID]
	if !ok {
		followupEphemeral(s, i, MsgAttachmentMissing)
		return
	}

	b.logger.Info(p.logLabel,
		"user", i.Member.User.Username,
		"filename", attachment.Filename,
		"size", attachment.Size,
	)

	if !strings.HasSuffix(strings.ToLower(attachment.Filename), p.extension) {
		followupEphemeral(s, i, fmt.Sprintf("BIOCOM: INVALID FILE TYPE. EXPECTED `%s`.", p.extension))
		return
	}

	safeName := sanitizeFilename(attachment.Filename)
	if !strings.HasSuffix(strings.ToLower(safeName), p.extension) {
		followupEphemeral(s, i, MsgInvalidFilename)
		return
	}

	savePath := filepath.Join(p.directory, safeName)
	if err := downloadFile(attachment.URL, savePath); err != nil {
		b.logger.Error("Failed to download file", "error", err)
		followupEphemeral(s, i, MsgDownloadFailure)
		return
	}

	content, err := os.ReadFile(savePath)
	if err != nil {
		b.logger.Error("Failed to open saved file", "error", err)
		followupEphemeral(s, i, MsgFileAccessFailure)
		return
	}

	result := ""
	if p.deliver != nil {
		result = "\n" + p.deliver(ctx, i, safeName, content)
	}

	_, err = s.ChannelMessageSendComplex(i.ChannelID, &discordgo.MessageSend{
		Content: fmt.Sprintf("BIOCOM: %s INGESTED.%s", p.noun, result),
		Files:   []*discordgo.File{{Name: safeName, Reader: bytes.NewReader(content)}},
	})
	if err != nil {
		b.logger.Error("Failed to broadcast file", "error", err)
		followupEphemeral(s, i, MsgBroadcastFailure+result)
		return
	}

	followupEphemeral(s, i, fmt.Sprintf("BIOCOM: %s `%s` STORED AND BROADCAST.%s", p.noun, safeName, result))
}

// handleUploadMission handles the /upload_mission command.
func (b *Bot) handleUploadMission(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	p := uploadParams{
		extension: ".pbo",
		directory: b.cfg.MissionsDir,
		noun:      "MISSION",
		logLabel:  "Mission upload",
	}
	if b.magpie != nil {
		p.deliver = b.deliverMission
	}
	b.handleUpload(ctx, s, i, p)
}

func (b *Bot) deliverMission(ctx context.Context, i *discordgo.InteractionCreate, name string, content []byte) string {
	replaced, err := b.magpie.UploadMission(ctx, name, i.Member.User.Username, content)
	switch {
	case err != nil:
		b.logger.Error("Failed to hand the mission to magpie", "filename", name, "error", err)
		return MsgMissionNotDelivered
	case replaced:
		return MsgMissionReplaced
	}
	return MsgMissionDelivered
}

// handleUploadPreset handles the /upload_preset command.
func (b *Bot) handleUploadPreset(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	p := uploadParams{
		extension: ".html",
		directory: b.cfg.PresetsDir,
		noun:      "PRESET",
		logLabel:  "Preset upload",
	}
	// Others can still share a preset in the chat. Adding mods to the servers is for fewer people.
	if b.magpie != nil && hasAnyRoleID(i.Member, b.cfg.Roles().Mods) {
		p.deliver = b.deliverPreset
	}
	b.handleUpload(ctx, s, i, p)
}

func (b *Bot) deliverPreset(ctx context.Context, i *discordgo.InteractionCreate, name string, content []byte) string {
	if err := b.magpie.AddPreset(ctx, strings.TrimSuffix(name, filepath.Ext(name)), i.Member.User.Username, string(content)); err != nil {
		b.logger.Error("Failed to hand the preset to magpie", "filename", name, "error", err)
		return MsgPresetNotDelivered
	}
	return MsgPresetDelivered
}

// handleContainers handles the /containers command.
func (b *Bot) handleContainers(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	if i.GuildID != b.cfg.GuildID {
		respondEphemeral(s, i, "BIOCOM: COMMAND UNAVAILABLE.")
		return
	}

	if !hasAnyRoleID(i.Member, b.cfg.Roles().Admin) {
		respondEphemeral(s, i, MsgUnauthorized)
		return
	}

	deferEphemeral(s, i)

	containers, err := b.cluster.List(ctx)
	if err != nil {
		b.logger.Error("Failed to list containers", "error", err)
		followupEphemeral(s, i, MsgClusterFailure)
		return
	}
	followupEphemeral(s, i, "BIOCOM: ACTIVE CONTAINERS\n"+formatContainers(containers))
}

// formatContainers shows each game server, and the services by namespace, naming those that are not well.
func formatContainers(all []cluster.Container) string {
	var servers, services []string
	type count struct {
		ready, all int
		bad        []string
	}
	counts := map[string]*count{}
	var order []string
	for _, c := range all {
		if c.Server {
			servers = append(servers, fmt.Sprintf("• `%s` — `%s` — `%s`", c.Name, c.Image, c.Status))
			continue
		}
		ns, short, _ := strings.Cut(c.Name, "/")
		if counts[ns] == nil {
			counts[ns] = &count{}
			order = append(order, ns)
		}
		counts[ns].all++
		if c.Ready {
			counts[ns].ready++
		} else {
			counts[ns].bad = append(counts[ns].bad, fmt.Sprintf("`%s` `%s`", short, c.Status))
		}
	}
	for _, ns := range order {
		n := counts[ns]
		line := fmt.Sprintf("• `%s` — %d/%d up", ns, n.ready, n.all)
		if len(n.bad) > 0 {
			line += " — " + strings.Join(n.bad, ", ")
		}
		services = append(services, line)
	}
	if len(servers) == 0 {
		servers = []string{"No game servers are running."}
	}
	out := strings.Join(servers, "\n") + "\n\nSERVICES\n" + strings.Join(services, "\n")
	if r := []rune(out); len(r) > 1900 {
		out = string(r[:1900]) + "\n…truncated"
	}
	return out
}

// downloadFile downloads a file from a URL to the specified path.
func downloadFile(url, path string) error {
	resp, err := http.Get(url)
	if err != nil {
		return fmt.Errorf("failed to download: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed with status: %d", resp.StatusCode)
	}

	out, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	defer out.Close()

	_, err = io.Copy(out, resp.Body)
	if err != nil {
		return fmt.Errorf("failed to write file: %w", err)
	}

	return nil
}

// handleAutocomplete responds to autocomplete interactions.
func (b *Bot) handleAutocomplete(s *discordgo.Session, i *discordgo.InteractionCreate) {
	data := i.ApplicationCommandData()
	if data.Name == "server" {
		b.autocompleteServer(s, i)
		return
	}

	// Names are only for those who may read the logs.
	if data.Name != "logs" || !hasAnyRoleID(i.Member, b.cfg.Roles().Admin) {
		s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
			Type: discordgo.InteractionApplicationCommandAutocompleteResult,
			Data: &discordgo.InteractionResponseData{},
		})
		return
	}

	var typed string
	for _, opt := range data.Options {
		if opt.Focused {
			typed = strings.ToLower(opt.StringValue())
			break
		}
	}

	ctx, cancel := context.WithTimeout(b.ctx, 5*time.Second)
	defer cancel()

	containers, err := b.cluster.List(ctx)
	if err != nil {
		b.logger.Error("Autocomplete: failed to list containers", "error", err)
		s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
			Type: discordgo.InteractionApplicationCommandAutocompleteResult,
			Data: &discordgo.InteractionResponseData{},
		})
		return
	}

	var choices []*discordgo.ApplicationCommandOptionChoice
	seen := map[string]bool{}
	for _, c := range containers {
		if seen[c.Name] {
			continue
		}
		seen[c.Name] = true
		if typed == "" || strings.Contains(strings.ToLower(c.Name), typed) {
			choices = append(choices, &discordgo.ApplicationCommandOptionChoice{
				Name:  c.Name,
				Value: c.Name,
			})
		}
		if len(choices) >= 25 {
			break
		}
	}

	s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionApplicationCommandAutocompleteResult,
		Data: &discordgo.InteractionResponseData{
			Choices: choices,
		},
	})
}

// handleLogs handles the /logs command.
func (b *Bot) handleLogs(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	if !hasAnyRoleID(i.Member, b.cfg.Roles().Admin) {
		respondEphemeral(s, i, MsgUnauthorized)
		return
	}

	deferEphemeral(s, i)

	data := i.ApplicationCommandData()

	var containerName, filter string
	for _, opt := range data.Options {
		switch opt.Name {
		case "container":
			containerName = opt.StringValue()
		case "filter":
			filter = opt.StringValue()
		}
	}

	if containerName == "" {
		followupEphemeral(s, i, "BIOCOM: CONTAINER NAME REQUIRED.")
		return
	}

	var match *regexp.Regexp
	if filter != "" {
		var err error
		if match, err = regexp.Compile(filter); err != nil {
			followupEphemeral(s, i, fmt.Sprintf("BIOCOM: INVALID REGEX.\n`%s`", err))
			return
		}
	}

	logs, err := b.cluster.Logs(ctx, containerName, match)
	switch {
	case errors.Is(err, cluster.ErrNotFound):
		followupEphemeral(s, i, fmt.Sprintf("BIOCOM: `%s` IS NOT RUNNING.", containerName))
		return
	case err != nil:
		b.logger.Error("Failed to fetch container logs", "container", containerName, "error", err)
		followupEphemeral(s, i, "BIOCOM: LOG RETRIEVAL FAILURE.")
		return
	case logs == "" && filter != "":
		followupEphemeral(s, i, fmt.Sprintf("BIOCOM: NO MATCHES for `%s` in `%s`.", filter, containerName))
		return
	case logs == "":
		followupEphemeral(s, i, fmt.Sprintf("BIOCOM: THE LOG OF `%s` IS EMPTY.", containerName))
		return
	}

	followupEphemeral(s, i, formatLogs(containerName, filter, logs))
}

// formatLogs keeps the end of the log, as much as a Discord message has room for.
func formatLogs(name, filter, logs string) string {
	head := fmt.Sprintf("BIOCOM: LOGS `%s`", name)
	if filter != "" {
		head += fmt.Sprintf(" (filter: `%s`)", filter)
	}
	logs = strings.ReplaceAll(logs, "```", "'''") // would end the block
	body, room := []rune(logs), max(100, 1880-len([]rune(head)))
	if len(body) > room {
		logs = "…truncated\n" + string(body[len(body)-room:])
	}
	return head + "\n```\n" + logs + "\n```"
}
