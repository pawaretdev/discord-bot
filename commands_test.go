package main

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"discord-bot/tracking"

	"github.com/bwmarrin/discordgo"
)

func TestFormatHistoryCountsThaiCharactersNotBytes(t *testing.T) {
	// Each line is ~45 Thai characters (~130 bytes); a byte count would fit only ~7.
	message := strings.Repeat("ก", 37)
	events := make([]tracking.Event, 30)
	for i := range events {
		events[i] = tracking.Event{Message: message, OccurredAt: "2026-09-21 20:29:36"}
	}

	got := formatHistory(events)

	if n := utf8.RuneCountInString(got); n > discordFieldLimit {
		t.Fatalf("history is %d characters", n)
	}
	shown := strings.Count(got, message)
	if shown < 15 {
		t.Fatalf("only %d events fit; the limit is being counted in bytes", shown)
	}
	if !strings.Contains(got, "more event(s)") {
		t.Fatalf("missing overflow note: %q", got)
	}
}

func TestFormatHistoryGroupsByDateAndEscapesMarkdown(t *testing.T) {
	got := formatHistory([]tracking.Event{
		{Message: "พัสดุถึงสาขา SRN_SP", OccurredAt: "2026-09-23 07:36:41", Location: "บางพลี, สมุทรปราการ"},
		{Message: "รับพัสดุ", OccurredAt: "2026-09-23 06:09:59"},
		{Message: "ส่งต่อ *ด่วน*", OccurredAt: "2026-09-22 19:46:46"},
		{Message: "unknown time", OccurredAt: "-"},
	})
	want := "**23 ก.ย. 2026**\n" +
		"`07:36` พัสดุถึงสาขา SRN\\_SP · บางพลี, สมุทรปราการ\n" +
		"`06:09` รับพัสดุ\n" +
		"**22 ก.ย. 2026**\n" +
		"`19:46` ส่งต่อ \\*ด่วน\\*\n" +
		"`-` unknown time"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestEmptyGuildCommandListSerializesAsArray(t *testing.T) {
	body, _ := json.Marshal([]*discordgo.ApplicationCommand{})
	if string(body) != "[]" {
		t.Fatalf("got %s", body)
	}
}
