package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/jeral-dev/takt/internal/artwork"
	"github.com/jeral-dev/takt/internal/audio"
	"github.com/jeral-dev/takt/internal/config"
	"github.com/jeral-dev/takt/internal/discordrpc"
	"github.com/jeral-dev/takt/internal/library"
	"github.com/jeral-dev/takt/internal/source/ytmusic"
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

	presence := discordrpc.New(discordrpc.Options{})
	defer func() { _ = presence.Close() }()

	remoteFactory := ui.RemoteFactory(func(extractor, ffmpegPath string) ui.RemoteService {
		return ytmusic.New(ytmusic.Options{
			Extractor:   extractor,
			FFmpegPath:  ffmpegPath,
			CacheTTLSec: cfg.YTMusicCacheTTLSec,
		})
	})
	var remote ui.RemoteService
	if cfg.YTMusicEnabled {
		remote = remoteFactory(cfg.YTMusicExtractor, cfg.FFmpegPath)
	}

	favoritesPath, favErr := config.FavoritesPath()
	if favErr != nil {
		fmt.Fprintln(os.Stderr, "takt: aviso:", favErr)
	}
	var favorites []config.Favorite
	if favoritesPath != "" {
		loaded, loadErr := config.LoadFavoritesFile(favoritesPath)
		if loadErr != nil {
			fmt.Fprintln(os.Stderr, "takt: aviso:", loadErr)
		} else {
			favorites = loaded
		}
	}

	extraRoots := make([]string, 0, 1)
	downloadsDir, dlErr := config.DownloadsDir()
	if dlErr != nil {
		fmt.Fprintln(os.Stderr, "takt: aviso:", dlErr)
	} else {
		extraRoots = append(extraRoots, downloadsDir)
		// Si la biblioteca guardada apuntaba a Downloads (necesario antes para
		// ver las descargas), se vuelve a la predeterminada: Downloads ya se
		// escanea siempre como raíz adicional.
		if cfg.LibraryDir != "" && samePath(libDir, downloadsDir) {
			if defDir, defErr := config.ResolveLibraryDir(""); defErr == nil {
				cfg.LibraryDir = ""
				libDir = defDir
			}
		}
	}
	scannerFactory := func(dir string) library.LibraryScanner {
		return library.NewScannerWithExtraRoots(dir, extraRoots...)
	}

	model := ui.NewModel(ui.Deps{
		Player:         player,
		Renderer:       artwork.NewRenderer(),
		Scanner:        scannerFactory(libDir),
		ScannerFactory: scannerFactory,
		Config:         cfg,
		LibraryDir:     libDir,
		AddonsDir:      addonsDir,
		Favorites:      favorites,
		FavoritesPath:  favoritesPath,
		Remote:         remote,
		RemoteFactory:  remoteFactory,
		Presence:       presence,
	})

	final, runErr := tea.NewProgram(model).Run()
	if finalModel, ok := final.(*ui.Model); ok {
		cfg.Volume = finalModel.Volume()
		cfg.LastAlbum = finalModel.SelectedAlbum()
		cfg.LastTrack = finalModel.SelectedTrackID()
		cfg.Shuffle = finalModel.Shuffle()
		cfg.RepeatOne = finalModel.RepeatOne()
		cfg.Theme = finalModel.Theme()
		cfg.LibraryDir = finalModel.LibraryDir()
		cfg.YTMusicEnabled = finalModel.YTMusicEnabled()
		cfg.YTMusicExtractor = finalModel.YTMusicExtractor()
		cfg.FFmpegPath = finalModel.FFmpegPath()
		cfg.DiscordRPCEnabled = finalModel.DiscordRPCEnabled()
		if saveErr := config.Save(cfg); saveErr != nil {
			fmt.Fprintln(os.Stderr, "takt: aviso:", saveErr)
		}
	}
	return runErr
}

func samePath(a, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return false
	}
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
