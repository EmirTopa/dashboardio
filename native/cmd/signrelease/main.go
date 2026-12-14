package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"dashboardio/native/internal/release"
)

func main() {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("DASHBOARDIO_UPDATE_SEED")))
	if err != nil || len(seed) != ed25519.SeedSize {
		log.Fatal("missing or invalid DASHBOARDIO_UPDATE_SEED")
	}
	key := ed25519.NewKeyFromSeed(seed)
	if len(os.Args) == 2 && os.Args[1] == "public" {
		fmt.Println(base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)))
		return
	}
	if len(os.Args) != 3 {
		log.Fatal("usage: signrelease vX.Y.Z directory")
	}
	dir := os.Args[2]
	f, err := os.Open(filepath.Join(dir, release.Installer))
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	hash, err := release.CopyHash(io.Discard, f)
	if err != nil {
		log.Fatal(err)
	}
	m := release.Manifest{Tag: os.Args[1], SHA256: hash}
	m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(key, m.Message()))
	if _, err = m.Verify(release.PublicKey(), "v0.0.0"); err != nil {
		log.Fatal(err)
	}
	data, err := json.Marshal(m)
	if err != nil {
		log.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "dashboardio-update.json"), data, 0644); err != nil {
		log.Fatal(err)
	}
}
