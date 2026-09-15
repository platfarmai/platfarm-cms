// svc-cms — PlatFarm content management service (specs/004).
// Editorial roles live here (L3); platform auth only supplies identity.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

type server struct {
	db *pgxpool.Pool
}

func main() {
	mustLoadPub()
	db := mustConnect(os.Getenv("DATABASE_URL"))
	if err := migrate(db); err != nil {
		log.Fatalf("migrate: %v", err)
	}
	s := &server{db: db}

	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())

	r.GET("/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })

	// Admin SPA embedded under /api/cms/console (SSO shell iframe; auth at gateway)
	mountConsole(r)

	// Public: published content only
	r.GET("/api/cms/public/contents", s.handlePublicList)
	r.GET("/api/cms/public/contents/:id", s.handlePublicGet)

	// Authenticated
	auth := r.Group("/api/cms", requireAuth)
	auth.GET("/me", s.handleMe)

	auth.GET("/contents", s.requireCMSRole(roleAdmin, roleEditor, roleAuthor), s.handleListContents)
	auth.POST("/contents", s.requireCMSRole(roleAdmin, roleEditor, roleAuthor), s.handleCreateContent)
	auth.GET("/contents/:id", s.requireCMSRole(roleAdmin, roleEditor, roleAuthor), s.handleGetContent)
	auth.PATCH("/contents/:id", s.requireCMSRole(roleAdmin, roleEditor, roleAuthor), s.handleUpdateContent)
	auth.POST("/contents/:id/:action", s.requireCMSRole(roleAdmin, roleEditor, roleAuthor), s.handleTransition)

	auth.GET("/members", s.requireCMSRole(roleAdmin), s.handleListMembers)
	auth.POST("/members", s.requireCMSRole(roleAdmin), s.handleInviteMember)

	log.Println("svc-cms listening on :8080")
	log.Fatal(r.Run(":8080"))
}

func mustConnect(url string) *pgxpool.Pool {
	if url == "" {
		log.Fatal("DATABASE_URL is required")
	}
	var db *pgxpool.Pool
	var err error
	for i := 0; i < 30; i++ {
		db, err = pgxpool.New(context.Background(), url)
		if err == nil {
			if err = db.Ping(context.Background()); err == nil {
				return db
			}
		}
		log.Printf("waiting for database (%d/30): %v", i+1, err)
		time.Sleep(2 * time.Second)
	}
	log.Fatalf("database unreachable: %v", err)
	return nil
}

func migrate(db *pgxpool.Pool) error {
	ctx := context.Background()
	_, err := db.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS cms_members (
			user_id    INT PRIMARY KEY,
			username   TEXT NOT NULL,
			role       TEXT NOT NULL CHECK (role IN ('admin','editor','author')),
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);
		CREATE TABLE IF NOT EXISTS contents (
			id         SERIAL PRIMARY KEY,
			title      TEXT NOT NULL,
			body       TEXT NOT NULL DEFAULT '',
			status     TEXT NOT NULL DEFAULT 'draft'
			           CHECK (status IN ('draft','in_review','published','archived')),
			owner_id   INT NOT NULL,
			owner_name TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`)
	return err
}
