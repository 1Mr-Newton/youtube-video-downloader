package main

import (
	"log"
	"os"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/joho/godotenv"

	"github.com/scytheralpha/youtube-video-downloader/internal/core"
)

func main() {
	// Load .env file
	godotenv.Load()

	app := fiber.New(fiber.Config{
		AppName:           "cobalt",
		ServerHeader:      "",
		DisableKeepalive:  false,
		StreamRequestBody: true,
	})

	app.Use(recover.New())

	app.Use(cors.New(cors.Config{
		AllowOrigins:  "*",
		AllowMethods:  "GET,POST",
		AllowHeaders:  "Origin,Content-Type,Accept",
		ExposeHeaders: "Content-Disposition",
	}))

	// GET / - Server info
	app.Get("/", core.GetServerInfo)

	// POST / - Process URL
	app.Post("/", core.ProcessURL)

	// GET /tunnel - Stream content
	app.Get("/tunnel", core.Tunnel)

	port := os.Getenv("API_PORT")
	if port == "" {
		port = "9000"
	}

	apiURL := os.Getenv("API_URL")
	if apiURL != "" {
		log.Printf("API_URL: %s", apiURL)
	}

	log.Printf("cobalt API running on :%s", port)
	log.Fatal(app.Listen(":" + port))
}
