package bot

import (
	"context"
	"fmt"
	"time"

	"github.com/bwmarrin/discordgo"
)

// Starting and stopping take a while. The bot says what it was asked to do right away, and changes that message when
// it is done.

const followFor = 14 * time.Minute // Discord lets a reply be changed for 15

var followEvery = 5 * time.Second

// outcome is what to say when a server has got somewhere. ok is false while it is still busy.
func outcome(action, name, state string) (text string, ok bool) {
	name = clip(name)
	switch {
	case state == "failing" && action != "stop":
		return fmt.Sprintf("`%s` DOES NOT START. ITS PAGE ON THE WEBSITE SAYS WHY: IS IT WORKING?", name), true
	case action == "stop" && state == "stopped":
		return fmt.Sprintf("`%s` IS OFF.", name), true
	case action == "stop" && state != "stopping":
		return fmt.Sprintf("`%s` WAS STARTED AGAIN.", name), true
	case action == "stop":
		return "", false
	case state == "running":
		return fmt.Sprintf("`%s` IS UP.", name), true
	case state == "stopped" || state == "stopping":
		return fmt.Sprintf("`%s` WAS STOPPED AGAIN.", name), true
	}
	return "", false
}

// follow calls done once, with how it ended.
func (b *Bot) follow(action, name string, done func(string)) {
	ctx, cancel := context.WithTimeout(b.ctx, followFor)
	defer cancel()
	for t := time.NewTicker(followEvery); ; {
		select {
		case <-b.ctx.Done(): // the bot stops
			return
		case <-ctx.Done():
			done(fmt.Sprintf("`%s` STILL IS NOT DONE AFTER %d MINUTES. CHECK ITS PAGE ON THE WEBSITE.", clip(name), int(followFor.Minutes())))
			return
		case <-t.C:
		}
		state, err := b.elephant.Progress(ctx, name)
		if err != nil {
			b.logger.Warn("Failed to follow a server", "server", name, "error", err)
			continue
		}
		if text, ok := outcome(action, name, state); ok {
			done(text)
			return
		}
	}
}

// post writes to a channel. Only these people are pinged. It gives the message's ID, "" if that failed.
func (b *Bot) post(s *discordgo.Session, channel, content string, ping []string) string {
	if channel == "" {
		return ""
	}
	m, err := s.ChannelMessageSendComplex(channel, &discordgo.MessageSend{Content: content, AllowedMentions: pingOnly(nil, ping)})
	if err != nil {
		b.logger.Warn("Failed to post", "channel", channel, "error", err)
		return ""
	}
	return m.ID
}

func (b *Bot) change(s *discordgo.Session, channel, id, content string) {
	if id == "" {
		return
	}
	if _, err := s.ChannelMessageEditComplex(&discordgo.MessageEdit{Channel: channel, ID: id, Content: &content, AllowedMentions: pingOnly(nil, nil)}); err != nil {
		b.logger.Warn("Failed to change a message", "channel", channel, "error", err)
	}
}
