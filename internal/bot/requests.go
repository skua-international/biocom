package bot

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/skua/biocom/internal/elephant"
)

// People who may not start or stop a server themselves may be allowed to ask. The question goes to the channel for
// requests, where an admin answers with a button. Who may ask and who may decide is up to the website.

// Buttons and forms carry what they do: request:<action>:<id>.
const requestButton = "request:"

const requestReason = "reason"

// Nobody is pinged by names or reasons people typed.
func pingOnly(roles, users []string) *discordgo.MessageAllowedMentions {
	return &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}, Roles: roles, Users: users}
}

// askAdmins posts a request with its buttons, unless it is there already.
func (b *Bot) askAdmins(ctx context.Context, s *discordgo.Session, r *elephant.Request) string {
	if b.cfg.RequestChannel == "" {
		return "BIOCOM: REQUESTS ARE NOT SET UP."
	}
	if r.Message != "" {
		return fmt.Sprintf("BIOCOM: YOU ASKED TO %s `%s` ALREADY. WAITING FOR AN ADMIN.", strings.ToUpper(r.Action), clip(r.Server))
	}
	id := strconv.FormatInt(r.ID, 10)
	content := requestText(r)
	send := &discordgo.MessageSend{AllowedMentions: pingOnly(nil, nil), Components: []discordgo.MessageComponent{
		discordgo.ActionsRow{Components: []discordgo.MessageComponent{
			discordgo.Button{Label: "Approve", Style: discordgo.SuccessButton, CustomID: requestButton + "approve:" + id},
			discordgo.Button{Label: "Approve with a note", Style: discordgo.SecondaryButton, CustomID: requestButton + "note:" + id},
			discordgo.Button{Label: "Deny", Style: discordgo.DangerButton, CustomID: requestButton + "deny:" + id},
		}},
	}}
	if b.cfg.RequestRole != "" {
		content = "<@&" + b.cfg.RequestRole + "> " + content
		send.AllowedMentions = pingOnly([]string{b.cfg.RequestRole}, nil)
	}
	send.Content = content
	m, err := s.ChannelMessageSendComplex(b.cfg.RequestChannel, send, discordgo.WithContext(ctx))
	if err != nil {
		b.logger.Error("Failed to post a request", "id", r.ID, "error", err)
		return "BIOCOM: COULD NOT REACH THE ADMINS. TRY AGAIN."
	}
	// Without this the request still works. Asking again would post it again, and it would keep its buttons when it expires.
	if err := b.elephant.Posted(ctx, r.ID, m.ID); err != nil {
		b.logger.Error("Failed to note where a request is", "id", r.ID, "error", err)
	}
	return fmt.Sprintf("BIOCOM: ASKED THE ADMINS TO %s `%s`. YOU WILL BE PINGED HERE WITH THE ANSWER.", strings.ToUpper(r.Action), clip(r.Server))
}

func requestText(r *elephant.Request) string {
	return fmt.Sprintf("BIOCOM: <@%s> ASKS TO %s `%s`.", r.AskerID, strings.ToUpper(r.Action), clip(r.Server))
}

// requestAnswer is the line about how a request ended.
func requestAnswer(r *elephant.Request) string {
	if r.State == "expired" {
		return "NOBODY ANSWERED IN TIME."
	}
	out := fmt.Sprintf("%s BY %s.", strings.ToUpper(r.State), clip(r.Decider))
	if r.Reason != "" {
		out += " REASON: " + quoted(r.Reason)
	}
	return out
}

// quoted shows what someone typed as it is, without letting it format or link anything.
func quoted(s string) string {
	return "`" + strings.ReplaceAll(s, "`", "'") + "`"
}

func (b *Bot) handleRequestButton(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	action, id, _ := strings.Cut(strings.TrimPrefix(i.MessageComponentData().CustomID, requestButton), ":")
	if b.elephant == nil || i.Member == nil || i.GuildID != b.cfg.GuildID {
		respondEphemeral(s, i, "BIOCOM: COMMAND UNAVAILABLE.")
		return
	}
	if action == "approve" {
		b.decideRequest(ctx, s, i, id, true, "")
		return
	}
	title, label := "Deny the request", "Why not?"
	if action == "note" {
		title, label = "Approve the request", "Note"
	}
	err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{Type: discordgo.InteractionResponseModal, Data: &discordgo.InteractionResponseData{
		CustomID: requestButton + action + ":" + id, Title: title,
		Components: []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{
			discordgo.TextInput{CustomID: requestReason, Label: label, Style: discordgo.TextInputShort, Required: true, MaxLength: 300},
		}}},
	}})
	if err != nil {
		b.logger.Error("Failed to ask for a reason", "error", err)
	}
}

func (b *Bot) handleRequestForm(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	data := i.ModalSubmitData()
	action, id, _ := strings.Cut(strings.TrimPrefix(data.CustomID, requestButton), ":")
	if b.elephant == nil || i.Member == nil || i.GuildID != b.cfg.GuildID {
		respondEphemeral(s, i, "BIOCOM: COMMAND UNAVAILABLE.")
		return
	}
	b.decideRequest(ctx, s, i, id, action == "note", formReason(data))
}

func formReason(data discordgo.ModalSubmitInteractionData) string {
	for _, row := range data.Components {
		if row, ok := row.(*discordgo.ActionsRow); ok {
			for _, c := range row.Components {
				if in, ok := c.(*discordgo.TextInput); ok && in.CustomID == requestReason {
					return in.Value
				}
			}
		}
	}
	return ""
}

// decideRequest passes the answer on. The website checks that this person may give it.
func (b *Bot) decideRequest(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate, id string, approve bool, reason string) {
	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{Type: discordgo.InteractionResponseDeferredMessageUpdate}); err != nil {
		b.logger.Error("Failed to answer a button", "error", err)
		return
	}
	r, late, err := b.elephant.Decide(ctx, i.Member.User.ID, id, approve, reason)
	if err != nil {
		var no *elephant.Refused
		if errors.As(err, &no) {
			b.onlyTo(s, i, fmt.Sprintf("BIOCOM: %s.", strings.ToUpper(strings.TrimSuffix(no.Reason, "."))))
			return
		}
		b.logger.Error("Request failed", "id", id, "error", err)
		b.onlyTo(s, i, MsgElephantFailure)
		return
	}
	content := requestText(r) + "\n" + requestAnswer(r)
	if _, err := s.InteractionResponseEdit(i.Interaction, &discordgo.WebhookEdit{Content: &content, Components: &[]discordgo.MessageComponent{}, AllowedMentions: pingOnly(nil, nil)}); err != nil {
		b.logger.Error("Failed to show the answer", "id", id, "error", err)
	}
	if late {
		b.onlyTo(s, i, "BIOCOM: THIS REQUEST WAS CLOSED ALREADY.")
		return
	}
	b.logger.Info("Request answered", "id", id, "state", r.State, "user", i.Member.User.Username)
	b.tellAsker(ctx, s, r)
}

// onlyTo answers the person who pressed. followupEphemeral would replace the request, which everyone can see.
func (b *Bot) onlyTo(s *discordgo.Session, i *discordgo.InteractionCreate, content string) {
	if _, err := s.FollowupMessageCreate(i.Interaction, false, &discordgo.WebhookParams{Content: content, Flags: discordgo.MessageFlagsEphemeral}); err != nil {
		b.logger.Error("Failed to answer", "error", err)
	}
}

func (b *Bot) tellAsker(ctx context.Context, s *discordgo.Session, r *elephant.Request) {
	if r.Place == "" {
		return
	}
	content := fmt.Sprintf("BIOCOM: <@%s> YOUR REQUEST TO %s `%s`: %s", r.AskerID, strings.ToUpper(r.Action), clip(r.Server), requestAnswer(r))
	if r.State == "approved" && r.Action != "stop" {
		content += " IT CAN TAKE A FEW MINUTES."
	}
	if _, err := s.ChannelMessageSendComplex(r.Place, &discordgo.MessageSend{Content: content, AllowedMentions: pingOnly(nil, []string{r.AskerID})}, discordgo.WithContext(ctx)); err != nil {
		b.logger.Warn("Failed to tell someone about their request", "id", r.ID, "error", err)
	}
}

// watchRequests takes the buttons off requests nobody answered.
func (b *Bot) watchRequests(s *discordgo.Session) {
	tick := time.NewTicker(5 * time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-b.ctx.Done():
			return
		case <-tick.C:
		}
		ctx, cancel := context.WithTimeout(b.ctx, time.Minute)
		gone, err := b.elephant.Expired(ctx)
		if err != nil {
			b.logger.Warn("Failed to look for requests that expired", "error", err)
		}
		for _, r := range gone {
			if r.Message != "" {
				content := requestText(r) + "\n" + requestAnswer(r)
				if _, err := s.ChannelMessageEditComplex(&discordgo.MessageEdit{Channel: b.cfg.RequestChannel, ID: r.Message, Content: &content, Components: &[]discordgo.MessageComponent{}, AllowedMentions: pingOnly(nil, nil)}, discordgo.WithContext(ctx)); err != nil {
					b.logger.Warn("Failed to close a request", "id", r.ID, "error", err)
				}
			}
			b.tellAsker(ctx, s, r)
		}
		cancel()
	}
}
