package bot

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/skua/biocom/internal/elephant"
)

// Buttons carry what they do: server:<action>:<name>.
const serverButton = "server:"

func serverCommand() *discordgo.ApplicationCommand {
	sub := func(name, description string) *discordgo.ApplicationCommandOption {
		return &discordgo.ApplicationCommandOption{
			Type: discordgo.ApplicationCommandOptionSubCommand, Name: name, Description: description,
			Options: []*discordgo.ApplicationCommandOption{{
				Type: discordgo.ApplicationCommandOptionString, Name: "name", Description: "Game server", Required: true, Autocomplete: true,
			}},
		}
	}
	return &discordgo.ApplicationCommand{
		Name:        "server",
		Description: "Start, stop or restart a game server, or ask an admin to",
		Options: []*discordgo.ApplicationCommandOption{
			sub("start", "Start a game server"),
			sub("stop", "Stop a game server"),
			sub("restart", "Restart a game server. Arma also gets the newest mods"),
			sub("update", "Get the newest mods for an Arma server"),
		},
	}
}

// handleServer handles /server. Starting happens right away; the rest throws people out, so it asks first.
func (b *Bot) handleServer(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	if b.elephant == nil || i.GuildID != b.cfg.GuildID || i.Member == nil {
		respondEphemeral(s, i, "BIOCOM: COMMAND UNAVAILABLE.")
		return
	}
	deferEphemeral(s, i)
	sub := i.ApplicationCommandData().Options[0]
	action, name := sub.Name, sub.Options[0].StringValue()
	if action == "start" {
		followupEphemeral(s, i, b.runServer(ctx, s, i, action, name))
		return
	}
	servers, err := b.elephant.Servers(ctx, i.Member.User.ID)
	if err != nil {
		followupEphemeral(s, i, b.serverFailure(action, name, err))
		return
	}
	if onlyAsks(servers, name) { // an admin decides, so there is nothing to confirm
		followupEphemeral(s, i, b.runServer(ctx, s, i, action, name))
		return
	}
	if action == "update" && !slices.ContainsFunc(servers, func(v elephant.Server) bool { return v.Name == name && v.Running }) { // throws nobody out
		followupEphemeral(s, i, b.runServer(ctx, s, i, action, name))
		return
	}
	content, ok := confirmServer(servers, action, name)
	edit := &discordgo.WebhookEdit{Content: &content}
	if ok {
		edit.Components = &[]discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{
			discordgo.Button{Label: strings.ToUpper(action[:1]) + action[1:], Style: discordgo.DangerButton, CustomID: serverButton + action + ":" + name},
			discordgo.Button{Label: "Cancel", Style: discordgo.SecondaryButton, CustomID: serverButton + "cancel:"},
		}}}
	}
	if _, err := s.InteractionResponseEdit(i.Interaction, edit); err != nil {
		b.logger.Error("Failed to ask for confirmation", "error", err)
	}
}

func onlyAsks(servers []elephant.Server, name string) bool {
	return slices.ContainsFunc(servers, func(v elephant.Server) bool { return v.Name == name && v.CanAsk && !v.CanOperate && !v.CanManage })
}

// confirmServer is the question before stopping or restarting; ok is false if there is nothing to ask.
func confirmServer(servers []elephant.Server, action, name string) (content string, ok bool) {
	for _, v := range servers {
		if v.Name != name {
			continue
		}
		if !v.Running {
			return fmt.Sprintf("BIOCOM: `%s` IS STOPPED ALREADY.", name), false
		}
		on := "PEOPLE ONLINE: UNKNOWN."
		if v.Players != nil {
			on = fmt.Sprintf("PEOPLE ONLINE: %d.", v.Players.Online)
		}
		return fmt.Sprintf("BIOCOM: %s `%s`? %s THEY WILL BE DISCONNECTED.", strings.ToUpper(action), name, on), true
	}
	return fmt.Sprintf("BIOCOM: NO SERVER `%s` THAT YOU MAY START OR STOP.", clip(name)), false
}

// handleServerButton does what was asked, or not. The website checks the person's roles again.
func (b *Bot) handleServerButton(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	action, name, _ := strings.Cut(strings.TrimPrefix(i.MessageComponentData().CustomID, serverButton), ":")
	update := func(content string) *discordgo.InteractionResponse {
		return &discordgo.InteractionResponse{Type: discordgo.InteractionResponseUpdateMessage,
			Data: &discordgo.InteractionResponseData{Content: content, Components: []discordgo.MessageComponent{}}}
	}
	if b.elephant == nil || i.Member == nil || action == "cancel" {
		s.InteractionRespond(i.Interaction, update("BIOCOM: CANCELLED."))
		return
	}
	// Takes the buttons away too, so that nobody presses twice.
	if err := s.InteractionRespond(i.Interaction, update("BIOCOM: WORKING…")); err != nil {
		b.logger.Error("Failed to answer a button", "error", err)
		return
	}
	followupEphemeral(s, i, b.runServer(ctx, s, i, action, name))
}

func (b *Bot) runServer(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate, action, name string) string {
	user := i.Member.User
	asked, game, err := b.elephant.Do(ctx, user.ID, action, name, i.ChannelID)
	if err != nil {
		return b.serverFailure(action, name, err)
	}
	if asked != nil {
		return b.askAdmins(ctx, s, asked)
	}
	b.logger.Info("Server command", "action", action, "server", name, "user", user.Username)
	// While a server is off, magpie only says that it began to download.
	off := false
	if action == "update" {
		state, err := b.elephant.Progress(ctx, name)
		off = err == nil && (state == "updating" || state == "stopped")
	}
	doing := fmt.Sprintf("BIOCOM: `%s` %s", clip(name), map[string]string{
		"update":  map[bool]string{true: "IS GETTING THE NEWEST MODS. IT STAYS OFF.", false: "IS GETTING THE NEWEST MODS. THEN IT RESTARTS."}[off],
		"start":   "IS STARTING. IT CAN TAKE A FEW MINUTES.",
		"stop":    "IS SHUTTING DOWN. IT SAVES FIRST.",
		"restart": "IS RESTARTING. IT SAVES FIRST.",
	}[action])
	// The admins see it too. Nobody has to do anything about it, so nobody is pinged.
	note := fmt.Sprintf("BIOCOM: <@%s> %s %s.", user.ID, map[string]string{"start": "STARTED", "stop": "STOPPED", "restart": "RESTARTED", "update": "UPDATED"}[action], named(game, name))
	id := b.post(s, b.cfg.RequestChannel, note, nil)
	if off {
		return doing
	}
	go b.follow(action, name, func(end string) {
		followupEphemeral(s, i, "BIOCOM: "+end)
		b.change(s, b.cfg.RequestChannel, id, note+" "+end)
	})
	return doing
}

func (b *Bot) serverFailure(action, name string, err error) string {
	var no *elephant.Refused
	if errors.As(err, &no) {
		return fmt.Sprintf("BIOCOM: `%s` REFUSED. %s.", clip(name), strings.ToUpper(strings.TrimSuffix(no.Reason, ".")))
	}
	b.logger.Error("Server command failed", "action", action, "server", name, "error", err)
	return MsgElephantFailure
}

// named is a server with the game it is for, when there are several kinds.
func named(game, name string) string {
	if game == "" {
		return "`" + clip(name) + "`"
	}
	return strings.ToUpper(game) + " SERVER `" + clip(name) + "`"
}

// clip keeps what people type from breaking out of the code marks or filling the message.
func clip(name string) string {
	name = strings.ReplaceAll(name, "`", "")
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60]) + "…"
	}
	return name
}

// serverChoices offers what makes sense: stopped servers to start, running ones to stop.
func serverChoices(servers []elephant.Server, action, typed string) []*discordgo.ApplicationCommandOptionChoice {
	out := []*discordgo.ApplicationCommandOptionChoice{}
	for _, v := range servers {
		if action == "update" && !v.Arma || action != "update" && v.Running == (action == "start") || !strings.Contains(strings.ToLower(v.Game+": "+v.Name), strings.ToLower(typed)) || len(out) == 25 {
			continue
		}
		label := v.Name
		if v.Game != "" {
			label = v.Game + ": " + label
		}
		if v.Players != nil {
			label += fmt.Sprintf(" (%d online)", v.Players.Online)
		}
		out = append(out, &discordgo.ApplicationCommandOptionChoice{Name: label, Value: v.Name})
	}
	return out
}

func (b *Bot) autocompleteServer(s *discordgo.Session, i *discordgo.InteractionCreate) {
	choices := []*discordgo.ApplicationCommandOptionChoice{}
	if sub := i.ApplicationCommandData().Options; b.elephant != nil && i.Member != nil && len(sub) == 1 && len(sub[0].Options) == 1 {
		ctx, cancel := context.WithTimeout(b.ctx, 2800*time.Millisecond) // Discord waits three seconds
		defer cancel()
		servers, err := b.elephant.Servers(ctx, i.Member.User.ID)
		var no *elephant.Refused
		if err != nil && !errors.As(err, &no) {
			b.logger.Warn("Autocomplete: failed to list servers", "error", err)
		}
		choices = serverChoices(servers, sub[0].Name, sub[0].Options[0].StringValue())
	}
	s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionApplicationCommandAutocompleteResult,
		Data: &discordgo.InteractionResponseData{Choices: choices},
	})
}
