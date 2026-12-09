# The one reader of the ADL files, shared by fitness/lib/lib.sh and every check in verify/. Hand-written and
# tested by verify/test-verify.sh.
#
# A statement starts at column 0. An indented line continues the statement above it, joined with one space.
# A blank line or a "#" line (a reason) ends the statement. One output line per statement, tab separated:
#
#   file  line  keyword  ref  text
#
# line is where the statement starts; keyword its first word; text the whole statement, joined. ref is the
# bracketed reference of a rule statement: "id" for a rule's headline, "id/case" for one of its cases. It is
# the bracket right after ASSERT, NEVER or WHEN, or the one right after THEN in "WHEN <state> THEN [id/case]".
# An indented line with no statement above it prints the keyword ORPHAN.
#
# Usage: awk -f adl.awk adl/*.adl

function flush() {
  if (text != "") {
    gsub(/\t/, " ", text)
    printf "%s\t%d\t%s\t%s\t%s\n", file, start, keyword(text), ref(text), text
  }
  text = ""
}

function keyword(s) {
  sub(/ .*/, "", s)
  return s
}

function ref(s,    k) {
  k = keyword(s)
  if (k != "ASSERT" && k != "NEVER" && k != "WHEN") return ""
  if (match(s, /^(ASSERT|NEVER|WHEN) \[[^]]*\]/)) return bracket(substr(s, RSTART, RLENGTH))
  if (k == "WHEN" && match(s, / THEN \[[^]]*\]/)) return bracket(substr(s, RSTART, RLENGTH))
  return ""
}

function bracket(s) {
  sub(/^[^[]*\[/, "", s)
  sub(/\]$/, "", s)
  return s
}

FNR == 1 { flush(); file = FILENAME }

/^[ \t]*$/ || /^#/ { flush(); next }

/^[ \t]/ {
  line = $0
  sub(/^[ \t]+/, "", line)
  if (text == "") { printf "%s\t%d\tORPHAN\t\t%s\n", file, FNR, line; next }
  text = text " " line
  next
}

{ flush(); text = $0; start = FNR }

END { flush() }
