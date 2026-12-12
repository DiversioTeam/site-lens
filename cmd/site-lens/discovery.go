package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"

	"github.com/DiversioTeam/site-lens/internal/crawl"
)

// Apply explicit owner expectations before sitemap expansion so a large
// manifest cannot exhaust the page cap before priority routes are sampled.
func addInventory(s *crawl.Scheduler, name, seed string) ([]string, string, error) {
	if name == "" || name == flagValueTrue {
		return nil, "", fmt.Errorf("--inventory requires a JSON file")
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, "", fmt.Errorf("open inventory: %w", err)
	}
	defer f.Close()
	priority, err := s.AddInventory(f, seed)
	if err != nil {
		return nil, "", err
	}
	data, err := json.Marshal(s.Discovery().Inventory)
	if err != nil {
		return nil, "", err
	}
	return priority, fmt.Sprintf("%x", sha256.Sum256(data)), nil
}
