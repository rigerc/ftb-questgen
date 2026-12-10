// Package questlog embeds the pinned Questlog 3.6.0 JSON Schema documents
// (QUESTLOG-PLAN.md §1 "Schema engine", §6 Q5) beside the files themselves.
//
// The QL2 validator compiles these documents at lint time. Embedding them
// keeps the binary self-contained — no cwd-relative schema path, no
// filesystem lookup — and makes the AGENTS.md no-network boundary structural:
// a `$schema` or `$ref` URL that tried to reach the network would hit a
// loader that only knows these five documents and fails instead of fetching.
//
// The documents carry relative `$ref`s ("common.json#/$defs/..."), so they
// must be compiled under one common URL directory. Base is that directory;
// it is a virtual file URL, not a real path, chosen so resolution is
// identical on every host (including Windows) and stable across runs.
// README.md documents the pin and the validator vetting.
package questlog

import "embed"

// Base is the virtual URL directory the documents compile under. It is a
// string-only base: internal/gates' loader maps it to the embedded files.
const Base = "file:///ftb-questgen/schemas/questlog/"

// FS holds the five schema documents, addressed by base name
// ("quest.json", "common.json", ...).
//
//go:embed common.json chapter.json quest.json objective.json reward.json
var FS embed.FS
