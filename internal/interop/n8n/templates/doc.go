// Package templates measures how much of n8n's public template library
// imports into KilasFlow with nothing left to replace (FEAT-274c4p).
//
// It is a measuring instrument and nothing ships from it. The corpus is the
// most-viewed templates on api.n8n.io, fetched whole by
// scripts/template-corpus-sync.sh into the gitignored fixtures/ directory and
// pinned by id and digest in MANIFEST.json. The templates are other people's
// work, so they are never committed: COVERAGE.md and coverage.json record only
// template ids, counts, n8n node type names and the names of their
// parameters and operations, which are n8n's schema, not an author's content.
//
// The scoreboard (TestTemplateCoverage) imports every template with the
// catalogue a default install serves and sorts it into tiers:
//
//	clean    n8n.Import accepted it and reported no blocking issue at all.
//	ready    the only blocking issues are credentials to attach, each of a
//	         type KilasFlow has and the imported node accepts. A template
//	         never carries its author's credentials, so this is where every
//	         template import ends, n8n's own included. Clean is a subset.
//	blocked  a node imported as a placeholder, at a version or with a
//	         setting or credential type KilasFlow cannot run, or the importer
//	         refused the file.
//
// For the blocked ones it names the n8n node types responsible and what about
// them blocked, and ranks them two ways: by templates touched, and greedily
// by templates made ready, which is the order gap work should be picked in. A
// template that was ready (or clean) in the committed baseline and no longer
// is fails the test; a gain passes and asks for the baseline to be
// regenerated.
package templates
