package dollcard

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/iotest"
	"time"

	memory "github.com/Neon-Dolls/neondoll/Core/Memory/SQLite"
	peer "github.com/Neon-Dolls/neondoll/Core/Peer"
	persistence "github.com/Neon-Dolls/neondoll/Core/Persistence"
	skill "github.com/Neon-Dolls/neondoll/Core/Skill"
	local "github.com/Neon-Dolls/neondoll/Core/Skill/Local"
	core "github.com/Neon-Dolls/neondoll/DollCard"
	state "github.com/Neon-Dolls/neondoll/DollState"
)

func TestV2TemplateAcceptedByMergedCore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "template")
	if err := CreateV2(dir, "synthetic-template", "Synthetic"); err != nil {
		t.Fatal(err)
	}
	path := dir + ".dollcard"
	if problems := Compress(dir, path); len(problems) != 0 {
		t.Fatal(problems)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := core.ReadArchiveBytes(raw, core.DefaultImportBounds())
	if err != nil || archive.Parsed.Report.FullRestoreEligible || archive.Index.SectionRepresented("peers") {
		t.Fatalf("Core template classification: %+v, %v", archive, err)
	}
	info, err := Inspect(path)
	if err != nil || info.Kind != "template" {
		t.Fatalf("template inspection: %+v, %v", info, err)
	}
}

func TestCoreAuthenticatedSnapshotSurvivesToolkitRepack(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	const dollID = "synthetic-doll"
	const proof = "synthetic high entropy fixture proof"
	source, err := persistence.NewStore(filepath.Join(root, "source.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	doll := state.NewDollState()
	doll.Identity = state.Identity{DollID: dollID, CanonicalName: "Synthetic"}
	if err := source.SaveDoll(ctx, &doll); err != nil {
		t.Fatal(err)
	}
	peers, err := peer.NewService(source.(peer.Store), dollID, peer.WithCredentialKey(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := peers.ObserveGateway(ctx, "synthetic-gateway", "test", "synthetic-account", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	const credential = "synthetic fixture credential"
	if _, err := peers.BootstrapPrimary(ctx, peer.BootstrapPrimaryRequest{EvidenceID: evidence.EvidenceID, DisplayName: "Synthetic Primary", Passphrase: credential, Provenance: "test"}); err != nil {
		t.Fatal(err)
	}
	recovery, err := peers.CreateDollCardRecovery(ctx, credential, proof)
	if err != nil {
		t.Fatal(err)
	}
	store := source.(core.FullV2Store)
	payload := []byte{0, 0xff, 7}
	path := "future/opaque.bin"
	section := core.SectionIndex{ID: "future", Kind: "future", SchemaVersion: 3,
		UnknownFields: core.UnknownFields{"vendor": json.RawMessage(`{"opaque":true}`)},
		Entries:       []core.ArchiveEntry{{Path: path, Size: uint64(len(payload)), SHA256: fmt.Sprintf("%x", sha256.Sum256(payload))}},
	}
	sectionJSON, err := json.Marshal(section)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveDollCardOpaqueSections(ctx, dollID, []persistence.DollCardOpaqueSection{{SectionID: "future", IndexJSON: sectionJSON, Payloads: map[string][]byte{path: payload}}}); err != nil {
		t.Fatal(err)
	}
	openRuntime := func(name string) (*memory.Provider, *local.Catalog) {
		t.Helper()
		provider, err := memory.Open(memory.Config{Path: filepath.Join(root, name+".sqlite"), DollID: dollID})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { provider.Close() })
		config := skill.DefaultConfiguration()
		config.Directory = filepath.Join(root, name+"-skills")
		if err := os.Mkdir(config.Directory, 0700); err != nil {
			t.Fatal(err)
		}
		catalog, err := local.Open(config, local.Options{})
		if err != nil {
			t.Fatal(err)
		}
		return provider, catalog
	}
	provider, catalog := openRuntime("source")
	original := filepath.Join(root, "original.dollcard")
	bounds := core.DefaultFullV2Bounds()
	if _, err := core.ExportFullV2FileWithRecovery(ctx, original, dollID, store, provider, catalog, recovery, bounds); err != nil {
		t.Fatal(err)
	}
	artifact, err := core.MigrationRecoveryArtifactForFile(original, recovery, proof, bounds)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "unpacked")
	if problems := Extract(original, dir); len(problems) != 0 {
		t.Fatal(problems)
	}
	repacked := filepath.Join(root, "repacked.dollcard")
	if problems := Compress(dir, repacked); len(problems) != 0 {
		t.Fatal(problems)
	}
	before, err := IndexArchive(original)
	if err != nil {
		t.Fatal(err)
	}
	after, err := IndexArchive(repacked)
	if err != nil || !reflect.DeepEqual(before, after) || !bytes.Equal(after[path], payload) {
		t.Fatalf("archive contents changed: %v", err)
	}
	info, err := Inspect(repacked)
	if err != nil || info.Kind != "private-migration-snapshot" {
		t.Fatalf("snapshot: %+v, %v", info, err)
	}
	destination, err := persistence.NewStore(filepath.Join(root, "destination.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer destination.Close()
	destinationProvider, destinationCatalog := openRuntime("destination")
	report, err := core.RestoreAuthenticatedMigrationV2File(ctx, repacked, destination.(core.FullV2Store), destinationProvider, destinationCatalog, bounds, artifact, proof)
	if err != nil || !report.Data.Complete || report.Operational.Status != persistence.MigrationAwaitingRecovery {
		t.Fatalf("Core authenticated restore: %+v, %v", report, err)
	}
}

func TestV2RejectsTamperAndUnsupportedRequiredSections(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "template")
	if err := CreateV2(dir, "synthetic", "Synthetic"); err != nil {
		t.Fatal(err)
	}
	files, err := IndexDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		change func(map[string][]byte)
	}{
		{"hash mismatch", func(files map[string][]byte) {
			data := bytes.Clone(files["identity.json"])
			data[0] = '!'
			files["identity.json"] = data
		}},
		{"missing entry", func(files map[string][]byte) { delete(files, "identity.json") }},
		{"unindexed entry", func(files map[string][]byte) { files["stray"] = nil }},
		{"unknown required", func(files map[string][]byte) {
			var index core.IndexV2
			if err := json.Unmarshal(files["card.json"], &index); err != nil {
				t.Fatal(err)
			}
			index.Sections = append(index.Sections, core.SectionIndex{ID: "future", Kind: "future", SchemaVersion: 1, Required: true, Empty: true})
			files["card.json"], _ = json.Marshal(index)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			candidate := make(map[string][]byte, len(files))
			for key, value := range files {
				candidate[key] = value
			}
			test.change(candidate)
			if problems := Validate(candidate); len(problems) == 0 {
				t.Fatal("invalid v2 passed")
			}
		})
	}
}

func TestV2ZIPRejectsDuplicateAndNoncanonicalNames(t *testing.T) {
	for _, names := range [][]string{{"card.json", "card.json"}, {"./card.json"}, {"card.json", "directory/"}} {
		var data bytes.Buffer
		zw := zip.NewWriter(&data)
		for _, name := range names {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if name != "directory/" {
				if _, err := w.Write([]byte(`{"version":2}`)); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		zr, err := zip.NewReader(bytes.NewReader(data.Bytes()), int64(data.Len()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := indexZipReader(zr); err == nil {
			t.Fatalf("accepted %v", names)
		}
	}
}

func TestV2InspectionAndCreationErrors(t *testing.T) {
	dir := t.TempDir()
	if err := CreateV2(filepath.Join(dir, "bad"), " ", "name"); err == nil {
		t.Fatal("accepted blank ID")
	}
	if err := CreateV2(dir, "example", "Name"); err == nil {
		t.Fatal("accepted existing destination")
	}
	if _, err := Inspect(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("inspected missing archive")
	}
	if _, err := Inspect(dir); err == nil {
		t.Fatal("inspected empty directory")
	}
	legacy := filepath.Join(dir, "legacy")
	if err := Create(legacy, "legacy", "Legacy"); err != nil {
		t.Fatal(err)
	}
	if info, err := Inspect(legacy); err != nil || info.Kind != "legacy-v1" {
		t.Fatalf("legacy inspection = %+v, %v", info, err)
	}
	template := filepath.Join(dir, "template")
	if err := CreateV2(template, "example", "Name"); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(template, "card.json")
	raw, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	var index core.IndexV2
	if err := json.Unmarshal(raw, &index); err != nil {
		t.Fatal(err)
	}
	delete(index.UnknownFields, templateMarker)
	raw, err = json.Marshal(index)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indexPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if info, err := Inspect(template); err != nil || info.Kind != "partial" {
		t.Fatalf("partial inspection = %+v, %v", info, err)
	}
}

func TestReadBudgetSeparatesIndexAndPayloadAndEnforcesCount(t *testing.T) {
	budget := &readBudget{payloadBytes: 2}
	if _, err := budget.read("payload", bytes.NewReader([]byte("ab"))); err != nil {
		t.Fatal(err)
	}
	if _, err := budget.read("card.json", bytes.NewReader([]byte("index"))); err != nil {
		t.Fatal(err)
	}
	if _, err := budget.read("extra", bytes.NewReader([]byte("x"))); err == nil {
		t.Fatal("accepted excess payload bytes")
	}
	if _, err := budget.read("card.json", iotest.ErrReader(errors.New("read error"))); err == nil {
		t.Fatal("ignored read error")
	}
	budget.files = maxCardFiles
	if _, err := budget.read("extra", bytes.NewReader(nil)); err == nil {
		t.Fatal("accepted excess file count")
	}
}

func TestZIPRejectsOversizedDeclarationBeforeInflating(t *testing.T) {
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	header := &zip.FileHeader{Name: "identity.json", Method: zip.Store, UncompressedSize64: maxCardBytes + 1}
	if _, err := writer.CreateRaw(header); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(data.Bytes()), int64(data.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := indexZipReader(reader); err == nil {
		t.Fatal("accepted oversized entry declaration")
	}
}

func TestInspectRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(root, "symlink")
	if err := os.Symlink(root, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := Inspect(link); err == nil {
		t.Fatal("followed symlink")
	}
}
