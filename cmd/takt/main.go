package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"github.com/jeral-dev/takt/internal/artwork"
	"github.com/jeral-dev/takt/internal/audio"
	"github.com/jeral-dev/takt/internal/config"
	"github.com/jeral-dev/takt/internal/library"
	"github.com/jeral-dev/takt/internal/ui"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "takt:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "takt: aviso:", err)
		cfg = config.Default()
	}

	libDir, err := config.ResolveLibraryDir(cfg.LibraryDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "takt: aviso:", err)
		cfg.LibraryDir = ""
		libDir, err = config.ResolveLibraryDir("")
		if err != nil {
			return err
		}
	}
	addonsDir, err := config.AddonsDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "takt: aviso:", err)
	}

	player := audio.NewPlayer()
	defer func() {
		if err := player.Close(); err != nil {
			fmt.Fprintln(os.Stderr, "takt: aviso:", err)
		}
	}()

	model := ui.NewModel(ui.Deps{
		Player:     player,
		Renderer:   artwork.NewRenderer(),
		Scanner:    library.NewScanner(libDir),
		Config:     cfg,
		LibraryDir: libDir,
		AddonsDir:  addonsDir,
	})

	final, runErr := tea.NewProgram(model).Run()
	if finalModel, ok := final.(*ui.Model); ok {
		cfg.Volume = finalModel.Volume()
		cfg.LastAlbum = finalModel.SelectedAlbum()
		cfg.LastTrack = finalModel.SelectedTrackID()
		cfg.Shuffle = finalModel.Shuffle()
		cfg.Theme = finalModel.Theme()
		cfg.LibraryDir = finalModel.LibraryDir()
		if saveErr := config.Save(cfg); saveErr != nil {
			fmt.Fprintln(os.Stderr, "takt: aviso:", saveErr)
		}
	}
	return runErr
}
