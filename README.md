# DollCard toolkit

`dollcard` creates, inspects, validates, extracts and packs NeonDoll ZIP
archives. Build it with `go build ./cmd/dollcard` or run it with
`go run ./cmd/dollcard`.

## Templates, partial archives and private snapshots

- **Template.** `create -version 2` creates an identity-only template with
  explicit partial coverage. It is suitable for sharing when its name and
  identifier are intended to be public.
- **Partial archive.** Coverage names the sections represented by the archive.
  An unrepresented section carries no assertion about the Doll's state.
- **Private migration snapshot.** Full coverage can carry retained Memory,
  Secrets, Peers and authority history. Handle both the ZIP and its extracted
  directory as private backup material.
- **Legacy v1.** Existing v1 cards remain readable and packable. `create`
  defaults to v1 for compatibility.

## Commands

Flags come before positional arguments.

```sh
dollcard create -version 2 -name "Synthetic template" ./template
dollcard validate ./template
dollcard compress ./template ./template.dollcard
dollcard inspect ./template.dollcard
dollcard extract ./template.dollcard ./unpacked

# Preserve a private snapshot across unpacking and repacking.
dollcard validate ./backup.dollcard
dollcard extract ./backup.dollcard ./backup-files
dollcard compress ./backup-files ./repacked.dollcard
```

`create -id ID` sets the identifier explicitly. The default name is the
directory basename and the default ID is random. V2 creation requires a new
directory. Extraction accepts a new or empty directory. See
[examples/minimal](examples/minimal) for v1 and
[examples/template-v2](examples/template-v2) for v2.

## Validation and interoperability

The v2 toolkit uses the archive index contract and integrity checks from merged
Core M10.4 at `1607fb25c2d8936041aca85ae189678629f2bbb7`. It validates required
sections and supported versions, canonical ZIP paths, unique entries, size and
SHA-256 for each indexed payload, and rejects unindexed files. The bounds are
64 sections, 4,096 payload entries, 64 MiB total decompressed payload, and a
separate 64 MiB index limit. Unknown optional sections and metadata are kept
opaque. `inspect` reports index compatibility and coverage. Its output can
include opaque index metadata and should be handled with the archive's privacy
requirements.

`compress` preserves the index and payload bytes. ZIP headers and compressed
bytes can change while the archive contents authenticated by Core stay identical.
Changing indexed content causes validation to fail until the index is updated
by its producer. Changing authenticated contents invalidates the original
recovery artifact. The toolkit has no automatic v1-to-v2 converter, checksum
repair command, or recovery material generator.

Core owns section-specific restore validation, authorization, operational
restoration and Primary Peer recovery. An archive that passes toolkit validation
still needs Core's restore checks and the independently held recovery material.
Use Core's `neondollcard` for the migration and keep the recovery artifact and
proof separate from the archive. The interoperability tests export a synthetic
snapshot through Core, repack it with this toolkit, and restore it through Core
using the original artifact, up to the normal recovery gate.

## License

MIT. See [LICENSE](LICENSE).
