// Command discord-bot runs the Discord slash-command bot.
package main

import (
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"discord-bot/tracking"

	"github.com/bwmarrin/discordgo"
)

func main() {
	token := mustEnv("DISCORD_BOT_TOKEN")
	appID := mustEnv("DISCORD_APPLICATION_ID")

	httpClient := &http.Client{Timeout: 15 * time.Second}
	bot := &Bot{
		tracking: tracking.NewService(
			tracking.NewFlash(httpClient),
			tracking.NewSPX(httpClient),
			tracking.NewThailandPost(httpClient, os.Getenv("THAILAND_POST_API_KEY")),
		),
	}

	session, err := discordgo.New("Bot " + token)
	if err != nil {
		log.Fatalf("create session: %v", err)
	}
	session.Identify.Intents = discordgo.IntentsGuilds

	registerCommands(session, appID, os.Getenv("DISCORD_GUILD_ID"))

	session.AddHandler(func(s *discordgo.Session, r *discordgo.Ready) {
		log.Printf("Discord bot logged in as %s!", r.User.String())
	})
	session.AddHandler(bot.onInteraction)

	if err := session.Open(); err != nil {
		log.Fatalf("open gateway: %v", err)
	}
	defer session.Close()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	log.Print("Shutting down")
}

func registerCommands(s *discordgo.Session, appID, guildID string) {
	log.Print("Started refreshing application (/) commands.")

	if _, err := s.ApplicationCommandBulkOverwrite(appID, "", commands()); err != nil {
		log.Printf("ERROR failed to register global commands: %v", err)
		return
	}
	log.Print("Global commands registered")

	// The old service registered clock-out commands per guild; an empty list removes them.
	if guildID != "" {
		if _, err := s.ApplicationCommandBulkOverwrite(appID, guildID, []*discordgo.ApplicationCommand{}); err != nil {
			log.Printf("ERROR failed to clear guild commands for %s: %v", guildID, err)
			return
		}
		log.Printf("Guild commands cleared for guild: %s", guildID)
	}
}

func mustEnv(key string) string {
	value := os.Getenv(key)
	if value == "" {
		log.Fatalf("missing required environment variable %s", key)
	}
	return value
}
