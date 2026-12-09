# shellcheck shell=bash
# fail_tags <output-file>: the tags a fitness function printed on its FAIL lines, one per line, sorted and unique:
# "<rule>" for a failure of the rule as a whole, "<rule>/<case>" for a failure of one case. Sourced by
# run-fixtures.sh and agree.sh, so the two read a function's verdict the same way.
fail_tags() {
  grep -oE '^FAIL \[[^]]+\]' "$1" | sed -E 's/^FAIL \[//; s/\]$//' | LC_ALL=C sort -u
}
