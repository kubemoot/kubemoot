The files are examples from the OMPI exchange-and-runtime working spec v0.6
(editors' draft of 2026-11-09; spec text is CC BY 4.0). `appendix-a-memory.json`
is the example memory at the top of the spec, `appendix-a-manifest.json` the
manifest example in Notes D.1 (the working text, which still reads
`protocol_version` 0.5), and `appendix-b-memory.json` the smallest conforming
memory (Appendix B, in interchange form). The tests check that the Kubemoot
schemas accept them, and reject memories that break the spec's tiers.

`spec-v0.6-fields.json` is the spec's field tables as data: the memory object's fields (section
1.3), the minimal profile (section 3.7), the manifest's fields (Notes D.1), the selections a manifest may
declare and the kinds of contributor. The compliance tests check every exported object and manifest
against it, and are pinned to this spec version, so they change together with the schemas and fixtures
when the spec moves.

The import's compliance tests (compliance_import_test.go) use the same fixtures: the spec's own examples are
imported, and an export read back gives the same facts.
