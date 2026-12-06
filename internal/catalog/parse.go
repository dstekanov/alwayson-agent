package catalog

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
)

const qnSuffix = ".catalog.json::"

// QN is the servicemap identity for one entry name.
// Label catalog and name web-0 is catalog//catalog.catalog.json::web-0.
func QN(mapName, name string) string {
	mapName = strings.TrimSpace(mapName)
	name = strings.TrimSpace(name)
	return mapName + "//" + mapName + qnSuffix + name
}

// Parse reads a servicemap catalog. Edge targets stay as written.
// A name is not a unique identity; the QN is.
func Parse(data []byte, mapName string) ([]Node, error) {
	mapName = strings.TrimSpace(mapName)
	if mapName == "" {
		return nil, fmt.Errorf("catalog map name is empty")
	}
	var doc struct {
		Entries []struct {
			Name     string         `json:"name"`
			Attrs    map[string]any `json:"attrs"`
			Calls    []string       `json:"calls"`
			CalledBy []string       `json:"called_by"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("catalog file: %w", err)
	}
	out := make([]Node, 0, len(doc.Entries))
	for _, entry := range doc.Entries {
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			continue
		}
		node := Node{
			Name:     name,
			QN:       QN(mapName, name),
			Identity: QN(mapName, name),
			Calls:    clean(entry.Calls),
			CalledBy: clean(entry.CalledBy),
		}
		attrs := stringAttrs(entry.Attrs)
		node.Team = attrs["team"]
		node.Namespace = attrs["namespace"]
		node.Domain = attrs["domain"]
		if tier, err := strconv.Atoi(attrs["tier"]); err == nil {
			node.Tier, node.TierKnown = tier, true
		}
		if blast, ok := parseUnit(attrs["blast_radius"]); ok {
			node.Blast, node.BlastKnown = blast, true
		}
		out = append(out, node)
	}
	return out, nil
}

// LoadFile reads a servicemap catalog from disk.
func LoadFile(path, mapName string) ([]Node, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("catalog file: %w", err)
	}
	return Parse(data, mapName)
}

func clean(items []string) []string {
	var out []string
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func stringAttrs(raw map[string]any) map[string]string {
	out := map[string]string{}
	for key, value := range raw {
		switch typed := value.(type) {
		case string:
			out[key] = strings.TrimSpace(typed)
		}
	}
	return out
}

func parseUnit(value string) (float64, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	n, err := strconv.ParseFloat(value, 64)
	if err != nil || n < 0 || n > 1 {
		return 0, false
	}
	return n, true
}
