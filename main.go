package main

import (
	"context"
	"log"
	"os"
	"time"

	"api-trade/config"
	"api-trade/database"
	"api-trade/routes"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	"github.com/gofiber/fiber/v3/middleware/logger"
	"github.com/gofiber/fiber/v3/middleware/recover"
)

func main() {
	command := "serve"
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	if len(os.Args) > 2 || (command != "serve" && command != "db-check" && command != "db-migrate") {
		log.Fatal("Usage: api-trade [serve|db-check|db-migrate]")
	}
	// Load config dari .env
	cfg := config.Load()
	if command != "serve" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		db, err := database.Open(ctx, cfg)
		if err != nil {
			log.Fatal(err)
		}
		defer database.Close(db)
		if command == "db-migrate" {
			if err := database.Migrate(ctx, db, true); err != nil {
				log.Fatal("PostgreSQL migration failed; inspect database permissions and schema")
			}
			log.Println("PostgreSQL schema ready (v1, v2, outcomes, scans, v3)")
		} else {
			log.Println("PostgreSQL connection verified; schema unchanged")
		}
		return
	}

	// Koneksi ke PostgreSQL
	database.Connect(cfg)
	defer database.Close(database.DB)

	// Setup Fiber
	app := fiber.New(fiber.Config{
		AppName: "AI Crypto Analysis API v1.0",
	})

	// Middleware global
	app.Use(recover.New())
	app.Use(cors.New(cors.Config{
		AllowOrigins: []string{"*"},
		AllowHeaders: []string{"Origin", "Content-Type", "Accept", "Authorization"},
		AllowMethods: []string{"GET", "POST", "PUT", "DELETE"},
	}))
	app.Use(logger.New(logger.Config{
		Format: "[${time}] ${status} - ${latency} ${method} ${path}\n",
	}))

	// Setup semua route
	routes.Setup(app, cfg)

	log.Printf("🚀 AI Crypto Analysis API berjalan di http://localhost:%s", cfg.Port)
	log.Fatal(app.Listen(":"+cfg.Port, fiber.ListenConfig{
		EnablePrintRoutes: true,
	}))
}
