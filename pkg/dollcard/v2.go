package dollcard

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	core "github.com/Neon-Dolls/neondoll/DollCard"
)

const templateMarker = "neondoll.dollcards.template"

func validateV2(files map[string][]byte) (core.ParsedIndex, error) {
	bounds := core.DefaultImportBounds()
	if uint64(len(files["card.json"])) > bounds.MaxDeclaredBytes {
		return core.ParsedIndex{}, core.ErrInvalidArchive
	}
	parsed, err := core.ParseContractIndex(files["card.json"], bounds)
	if err != nil {
		return parsed, err
	}
	if parsed.Report.Status == core.CompatibilityIncompatible {
		return parsed, fmt.Errorf("%w: %v", core.ErrUnsupportedRequired, parsed.Report.Issues)
	}
	count := 1
	for _, section := range parsed.V2.Sections {
		for _, entry := range section.Entries {
			data, ok := files[entry.Path]
			if !ok || core.ValidateEntryData(entry, data) != nil {
				return parsed, fmt.Errorf("%w: %q is missing or fails integrity validation", core.ErrInvalidArchive, entry.Path)
			}
			for parent := filepath.ToSlash(filepath.Dir(entry.Path)); parent != "."; parent = filepath.ToSlash(filepath.Dir(parent)) {
				if _, exists := files[parent]; exists {
					return parsed, fmt.Errorf("%w: file/directory collision at %q", core.ErrInvalidArchive, parent)
				}
			}
			count++
		}
	}
	if count != len(files) {
		return parsed, fmt.Errorf("%w: unindexed files", core.ErrInvalidArchive)
	}
	return parsed, nil
}

func isV2(data []byte) bool {
	var header cardHeader
	return json.Unmarshal(data, &header) == nil && header.Version == core.ContractVersion2
}

// CreateV2 creates an identity-only template with explicit partial coverage.
func CreateV2(dir, dollID, name string) error {
	if strings.TrimSpace(name) == "" || strings.TrimSpace(dollID) == "" {
		return fmt.Errorf("dollcard: name and Doll ID are required")
	}
	data, err := json.Marshal(struct {
		StateVersion int      `json:"state_version"`
		Identity     identity `json:"identity"`
	}{1, identity{DollID: dollID, CanonicalName: name}})
	if err != nil {
		return err
	}
	index := core.IndexV2{
		Version: core.ContractVersion2, DollID: dollID,
		Coverage:      &core.ArchiveCoverage{Mode: core.CoveragePartial, RepresentedSections: []string{"identity"}},
		UnknownFields: core.UnknownFields{templateMarker: json.RawMessage("true")},
	}
	for _, kind := range []core.SectionKind{
		core.SectionIdentity, core.SectionSoul, core.SectionSelf, core.SectionAvatar, core.SectionPreferences,
		core.SectionSecrets, core.SectionSkills, core.SectionMemories, core.SectionPeers, core.SectionAuthority,
		core.SectionDrives, core.SectionGoals, core.SectionIntentions, core.SectionExtensions,
		core.SectionLegacyOwner, core.SectionLegacyAuth,
	} {
		section := core.SectionIndex{ID: string(kind), Kind: kind, SchemaVersion: 1, Required: true, Empty: kind != core.SectionIdentity}
		if !section.Empty {
			section.Entries = []core.ArchiveEntry{{Path: "identity.json", Size: uint64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}}
		}
		index.Sections = append(index.Sections, section)
	}
	header, err := json.Marshal(index)
	if err != nil {
		return err
	}
	if _, err := validateV2(map[string][]byte{"card.json": header, "identity.json": data}); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "identity.json"), data, 0600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "card.json"), header, 0600)
}

type Inspection struct {
	Version int                       `json:"version"`
	Kind    string                    `json:"kind"`
	Index   *core.IndexV2             `json:"index,omitempty"`
	Report  *core.CompatibilityReport `json:"compatibility,omitempty"`
}

// Inspect reports archive coverage without reading out section contents.
func Inspect(path string) (Inspection, error) {
	files, err := indexPath(path)
	if err != nil {
		return Inspection{}, err
	}
	if problems := Validate(files); len(problems) != 0 {
		return Inspection{}, fmt.Errorf("%s", strings.Join(DescribeProblems(problems), "\n"))
	}
	if !isV2(files["card.json"]) {
		return Inspection{Version: 1, Kind: "legacy-v1"}, nil
	}
	parsed, err := validateV2(files)
	if err != nil {
		return Inspection{}, err
	}
	kind := "partial"
	_, hasIdentity := files["identity.json"]
	if parsed.Report.FullRestoreEligible {
		kind = "private-migration-snapshot"
	} else if string(parsed.V2.UnknownFields[templateMarker]) == "true" && len(files) == 2 && hasIdentity &&
		len(parsed.V2.Sections) == 16 && parsed.V2.SectionRepresented("identity") &&
		parsed.V2.Coverage != nil && len(parsed.V2.Coverage.RepresentedSections) == 1 {
		kind = "template"
	}
	return Inspection{Version: 2, Kind: kind, Index: parsed.V2, Report: &parsed.Report}, nil
}
