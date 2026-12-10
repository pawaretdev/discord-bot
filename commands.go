package main

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"discord-bot/tracking"

	"github.com/bwmarrin/discordgo"
)

// Discord's hard cap on the length of a single embed field value, in characters.
const discordFieldLimit = 1024

const (
	colorSuccess  = 0x00ff00
	colorError    = 0xff0000
	colorTracking = 0x3498db
)

type Bot struct {
	tracking *tracking.Service
}

func commands() []*discordgo.ApplicationCommand {
	choices := make([]*discordgo.ApplicationCommandOptionChoice, 0, len(tracking.Codes))
	for _, code := range tracking.Codes {
		choices = append(choices, &discordgo.ApplicationCommandOptionChoice{Name: tracking.Labels[code], Value: string(code)})
	}

	return []*discordgo.ApplicationCommand{
		{Name: "ping", Description: "Check bot latency"},
		{
			Name:        "track",
			Description: "Check parcel status by tracking number",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "number", Description: "Tracking number", Required: true},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "carrier",
					Description: "Force a carrier instead of auto-detecting",
					Choices:     choices,
				},
			},
		},
	}
}

func (b *Bot) onInteraction(s *discordgo.Session, i *discordgo.InteractionCreate) {
	if i.Type != discordgo.InteractionApplicationCommand {
		return
	}

	switch name := i.ApplicationCommandData().Name; name {
	case "ping":
		b.handlePing(s, i)
	case "track":
		b.handleTrack(s, i)
	default:
		log.Printf("WARN unknown command: %s", name)
	}
}

// ==================== Ping Command ====================

func (b *Bot) handlePing(s *discordgo.Session, i *discordgo.InteractionCreate) {
	err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Content: "Pinging..."},
	})
	if err != nil {
		log.Printf("ERROR ping reply: %v", err)
		return
	}

	sent, err := s.InteractionResponse(i.Interaction)
	if err != nil {
		log.Printf("ERROR ping fetch reply: %v", err)
		return
	}
	created, _ := discordgo.SnowflakeTimestamp(i.ID)

	embed := successEmbed("🏓 Pong!")
	embed.Fields = []*discordgo.MessageEmbedField{
		{Name: "Roundtrip Latency", Value: fmt.Sprintf("%dms", sent.Timestamp.Sub(created).Milliseconds()), Inline: true},
		{Name: "Websocket Latency", Value: fmt.Sprintf("%dms", s.HeartbeatLatency().Milliseconds()), Inline: true},
	}
	editReply(s, i, embed, "")
}

// ==================== Parcel Tracking Command ====================

func (b *Bot) handleTrack(s *discordgo.Session, i *discordgo.InteractionCreate) {
	// Defer first: carrier lookups can outlast Discord's 3-second reply deadline.
	err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
	})
	if err != nil {
		log.Printf("ERROR track defer: %v", err)
		return
	}

	var number string
	var carrier tracking.CarrierCode
	for _, opt := range i.ApplicationCommandData().Options {
		switch opt.Name {
		case "number":
			number = tracking.Normalize(opt.StringValue())
		case "carrier":
			carrier = tracking.CarrierCode(opt.StringValue())
		}
	}

	if number == "" {
		editReply(s, i, errorEmbed("Please provide a tracking number."), "")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	lookup := b.tracking.Track(ctx, number, carrier)

	if lookup.Result == nil {
		editReply(s, i, trackingNotFoundEmbed(number, lookup), "")
		return
	}
	editReply(s, i, trackingEmbed(lookup.Result), "")
}

func trackingEmbed(result *tracking.Result) *discordgo.MessageEmbed {
	embed := successEmbed("📦 Parcel Status")
	embed.Color = colorTracking
	embed.Fields = []*discordgo.MessageEmbedField{
		{Name: "Tracking Number", Value: "`" + result.TrackingNumber + "`", Inline: true},
		{Name: "Carrier", Value: tracking.Labels[result.Carrier], Inline: true},
		{Name: "Status", Value: escapeMarkdown(orDash(result.Status))},
	}

	// Some carriers only report a destination, so skip the arrow when there is no origin.
	switch {
	case result.Origin != "" && result.Destination != "":
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{Name: "Route", Value: escapeMarkdown(result.Origin + " → " + result.Destination)})
	case result.Origin != "":
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{Name: "Origin", Value: escapeMarkdown(result.Origin)})
	case result.Destination != "":
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{Name: "Destination", Value: escapeMarkdown(result.Destination)})
	}

	if len(result.Events) > 0 {
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{Name: "History", Value: formatHistory(result.Events)})
	}
	return embed
}

// overflowNoteReserve keeps room for the "...and N more" line under the field limit.
const overflowNoteReserve = 40

var thaiMonths = [...]string{"ม.ค.", "ก.พ.", "มี.ค.", "เม.ย.", "พ.ค.", "มิ.ย.", "ก.ค.", "ส.ค.", "ก.ย.", "ต.ค.", "พ.ย.", "ธ.ค."}

// formatHistory groups events under a date heading with one "`HH:MM` message"
// line each, newest first, and stops before Discord's field limit.
// Thai text is multi-byte, so length is counted in runes.
func formatHistory(events []tracking.Event) string {
	lines := make([]string, 0, len(events)*2)
	length := 0
	shown := 0
	lastDate := ""

	for _, event := range events {
		date, clock := splitTimestamp(event.OccurredAt)

		var chunk []string
		if date != "" && date != lastDate {
			chunk = append(chunk, "**"+date+"**")
		}
		line := escapeMarkdown(event.Message)
		if clock != "" {
			line = "`" + clock + "` " + line
		}
		if event.Location != "" {
			line += " · " + escapeMarkdown(event.Location)
		}
		chunk = append(chunk, line)

		chunkLength := 0
		for _, l := range chunk {
			// +1 for the newline that joins it to the previous line.
			chunkLength += utf8.RuneCountInString(l) + 1
		}
		if length+chunkLength > discordFieldLimit-overflowNoteReserve {
			break
		}

		lines = append(lines, chunk...)
		length += chunkLength
		shown++
		if date != "" {
			lastDate = date
		}
	}

	if remaining := len(events) - shown; remaining > 0 {
		lines = append(lines, fmt.Sprintf("_...and %d more event(s)_", remaining))
	}
	return strings.Join(lines, "\n")
}

// splitTimestamp turns "2026-09-23 10:59:30" into ("23 ก.ย. 2026", "10:59").
// A value it cannot parse is shown as is, without a date heading.
func splitTimestamp(occurredAt string) (date, clock string) {
	t, err := time.Parse(time.DateTime, occurredAt)
	if err != nil {
		return "", occurredAt
	}
	return fmt.Sprintf("%d %s %d", t.Day(), thaiMonths[t.Month()-1], t.Year()), t.Format("15:04")
}

// escapeMarkdown stops carrier text such as "MSY_SP" from turning into italics.
var escapeMarkdown = strings.NewReplacer(
	`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "\\`", "|", `\|`, ">", `\>`,
).Replace

func trackingNotFoundEmbed(number string, lookup tracking.Lookup) *discordgo.MessageEmbed {
	embed := errorEmbed(fmt.Sprintf("No parcel found for `%s`.", number))

	if len(lookup.Attempted) > 0 {
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{Name: "Carriers checked", Value: labels(lookup.Attempted)})
	}
	if len(lookup.Unconfigured) > 0 {
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{
			Name:  "Not configured",
			Value: labels(lookup.Unconfigured) + " (missing API credentials)",
		})
	}
	return embed
}

// ==================== Embed Helpers ====================

func successEmbed(title string) *discordgo.MessageEmbed {
	return &discordgo.MessageEmbed{Title: title, Color: colorSuccess, Timestamp: time.Now().Format(time.RFC3339)}
}

func errorEmbed(description string) *discordgo.MessageEmbed {
	return &discordgo.MessageEmbed{
		Title:       "❌ Error",
		Description: description,
		Color:       colorError,
		Timestamp:   time.Now().Format(time.RFC3339),
	}
}

func editReply(s *discordgo.Session, i *discordgo.InteractionCreate, embed *discordgo.MessageEmbed, content string) {
	_, err := s.InteractionResponseEdit(i.Interaction, &discordgo.WebhookEdit{
		Content: &content,
		Embeds:  &[]*discordgo.MessageEmbed{embed},
	})
	if err != nil {
		log.Printf("ERROR editing reply for %s: %v", i.ApplicationCommandData().Name, err)
	}
}

func labels(codes []tracking.CarrierCode) string {
	names := make([]string, len(codes))
	for idx, code := range codes {
		names[idx] = tracking.Labels[code]
	}
	return strings.Join(names, ", ")
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
