#!/usr/bin/env bash
# Rule: tool-images
# ADL: NEVER [tool-images] a tool server takes added tools that can change under it: an image without a digest, a mount that can be written, or an install when its pod starts
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: the production-config, production-code and chart-files readers, judged by yq, jq, awk and grep
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init tool-images "${1:-}"

definitions=(operator/config/crd/bases/kubemoot.ai_mcpservers.yaml
  operator/chart/kubemoot-operator/crds/kubemoot.ai_mcpservers.yaml)
builder=operator/internal/controller/mcpserver_controller.go
chart=operator/chart/kubemoot-operator

# file_lines <path>: of the reader lines on stdin, those of one file, as written in it.
file_lines() {
  awk -v p="./$1:" 'index($0, p) == 1 { s = substr($0, length(p) + 1); sub(/^[0-9]+:/, "", s); print s }'
}

# pattern_requires_digest <pattern>: every top-level branch ends, anchored, in @sha256: and 64 lowercase hex digits.
# A plain group around that ending is looked into; a group with a choice or a quantifier is not an ending.
pattern_requires_digest() {
  P="$1" awk '
    # scan(s): splits s at its top-level bars into part[1..n]; open_at is where the last group closed at the end of s began.
    function scan(s,    i, c, depth, cls, from, stack) {
      n = 0; from = 1; open_at = 0
      for (i = 1; i <= length(s); i++) {
        c = substr(s, i, 1)
        if (c == "\\") { i++; continue }
        if (cls) { if (c == "]") cls = 0; continue }
        if (c == "[") cls = 1
        else if (c == "(") stack[++depth] = i
        else if (c == ")") { if (i == length(s)) open_at = stack[depth]; depth-- }
        else if (c == "|" && depth == 0) { part[++n] = substr(s, from, i - from); from = i + 1 }
      }
      part[++n] = substr(s, from)
    }
    function ends_in_digest(b,    inner) {
      if (b !~ /\$$/) return 0
      b = substr(b, 1, length(b) - 1)
      while (b ~ /\)$/) {
        scan(b)
        if (!open_at) return 0
        inner = substr(b, open_at + 1, length(b) - open_at - 1)
        sub(/^\?:/, "", inner)
        scan(inner)
        if (n > 1) return 0
        b = substr(b, 1, open_at - 1) inner
      }
      return b ~ /@sha256:(\[a-f0-9\]|\[0-9a-f\]|\[a-f\\d\]|\[\\da-f\])\{64\}$/
    }
    BEGIN {
      scan(ENVIRON["P"])
      count = n
      for (k = 1; k <= count; k++) branch[k] = part[k]
      for (k = 1; k <= count; k++) if (!ends_in_digest(branch[k])) exit 1
    }'
}

# check_definition <file> <config lines>: every imageVolumes schema requires an image pinned by digest.
check_definition() {
  local file="$1" entries required pattern
  if ! entries="$(file_lines "${file}" <<<"$2" | yq -o=json '.' - |
    jq -r '.. | objects | .properties? | objects | select(has("imageVolumes")) | .imageVolumes
           | "\((.items.required? // []) | index("image") != null)\t\(.items.properties.image.pattern? // "")"')"; then
    arch_fail unpinned-image "${file} could not be read as YAML"
    return
  fi
  while IFS=$'\t' read -r required pattern; do
    [ -n "${required}" ] || continue
    [ "${required}" = true ] || arch_fail unpinned-image "${file}: an imageVolumes entry does not require the image field"
    pattern_requires_digest "${pattern}" ||
      arch_fail unpinned-image "${file}: the image pattern of an imageVolumes entry does not end by requiring a sha256 digest: '${pattern}'"
  done <<<"${entries}"
}

# writable_mounts: of the Go code on stdin, each mount made in a function that makes image volumes, or ranges over
# them, that does not set read-only to true. Nothing is printed when the file makes no image volume.
writable_mounts() {
  awk '
    # close_of(s, i): where the brace opened at i closes.
    function close_of(s, i,    d, c) {
      for (; i <= length(s); i++) {
        c = substr(s, i, 1)
        if (c == "{") d++
        else if (c == "}" && --d == 0) return i
      }
      return length(s)
    }
    function judge(lit, var, fn) {
      if (lit ~ /ReadOnly:[ \t]*true([^A-Za-z0-9_]|$)/) return
      if (var != "" && lit !~ /ReadOnly:/ && body ~ ("(^|[^A-Za-z0-9_])" var "\\.ReadOnly = true([^A-Za-z0-9_]|$)")) return
      gsub(/[ \t\n]+/, " ", lit)
      bad[++nbad] = fn ": " lit
    }
    # elements(lit, fn): judges each element of a slice literal.
    function elements(lit, fn,    i, e) {
      for (i = index(lit, "{") + 1; i < length(lit); i++) {
        if (substr(lit, i, 1) != "{") continue
        e = close_of(lit, i)
        judge(substr(lit, i, e - i + 1), "", fn)
        i = e
      }
    }
    function mounts(fn,    rest, start, head, lit, e, var) {
      rest = body
      while (match(rest, /VolumeMount\{/)) {
        start = RSTART + RLENGTH - 1
        head = substr(rest, 1, RSTART - 1)
        e = close_of(rest, start)
        lit = substr(rest, start, e - start + 1)
        if (head ~ /\[\][A-Za-z0-9_]*\.?$/) elements(lit, fn)
        else {
          var = ""
          if (match(head, /[A-Za-z_][A-Za-z0-9_]* :?= &?[A-Za-z0-9_]*\.?$/)) {
            var = substr(head, RSTART)
            sub(/ .*/, "", var)
          }
          judge(lit, var, fn)
        }
        rest = substr(rest, e + 1)
      }
    }
    { sub(/[ \t]\/\/.*$/, "") }
    /^func / { body = ""; name = $0; inside = 1 }
    inside { body = body $0 "\n" }
    inside && /^}|^func .*\}[ \t]*$/ {
      inside = 0
      if (body ~ /ImageVolumeSource\{/) made = 1
      if (body ~ /ImageVolumeSource\{|range [^\n]*\.ImageVolumes[^A-Za-z0-9_]/) mounts(name)
    }
    END { if (made) for (k = 1; k <= nbad; k++) print bad[k] }'
}

# strip_helm_comments: drops the lines that hold nothing but Helm comments (allowance tool-images/comment).
strip_helm_comments() {
  awk '{
    rest = $0
    gsub(/\{\{-?[ \t]*\/\*([^*]|\*+[^*\/])*\*+\/[ \t]*-?\}\}/, "", rest)
    if (rest == $0 || rest !~ /^[ \t]*$/) print
  }'
}

# commands: the lines on stdin as command text: quotes, commas and brackets become spaces, and the items of a list
# written one to a line are joined to the line before them.
commands() {
  awk '{
    item = ($0 ~ /^[ \t]*(- |["`\047])/ && $0 !~ /^[ \t]*- [A-Za-z0-9_.-]+:([ \t]|$)/)
    opener = (held ~ /(command|args|Command|Args):[ \t]*$|[\[{(,][ \t]*$/)
    text = $0
    sub(/^[ \t]*- /, "", text)
    gsub(/["`\047,\[\]{}()]/, " ", text)
    gsub(/[ \t]+/, " ", text)
    if (NR > 1 && (item || opener)) { joined = joined " " text }
    else { if (NR > 1) print joined; joined = text }
    held = $0
  } END { if (NR) print joined }' | sed -E 's/[ \t]+/ /g'
}

# install_steps: the command lines on stdin that fetch a program. A curl or wget that only asks the pod itself
# installs nothing (allowance tool-images/local-probe); a container running a program of its own image matches
# nothing here (allowance tool-images/own-program).
install_steps() {
  local text start flags fetch
  text="$(cat)"
  start='(^|[^A-Za-z0-9_.-])'
  flags='( -[^ ;|&]+)*'
  grep -E "${start}(apt-get|apt|aptitude|yum|dnf|microdnf|tdnf|zypper|apk|brew|conda|mamba|pip|pip3|pipx|npm|pnpm|yarn|bun|gem|cargo|krew|uv pip|uv tool)${flags} (install|add|ci|i)( |;|\$)" <<<"${text}"
  grep -E "${start}(go${flags} (install|get)|pacman -S[a-z]*|git( -[^ ]+( [^ -][^ ]*)?)* clone)( |\$)" <<<"${text}"
  grep -E "${start}(uvx|bunx|uv tool run|pipx run|pnpm dlx|yarn dlx|bun x|npm exec)( |\$)" <<<"${text}"
  grep -E "${start}npx " <<<"${text}" | grep -vE 'npx( -[^ ]+)* (--no-install|--no|--offline)( |$)'
  # Each curl or wget is judged alone, up to the end of its own command.
  fetch="$(sed -E 's/(;|\|\||\||&&)/\n/g' <<<"${text}" | grep -oE "${start}(curl|wget) [^ ].*")"
  awk '{
    line = $0
    own = gsub(/(^| |=|\/\/|@)(localhost|127\.0\.0\.1)([:\/? ]|$)/, "&", line)
    all = gsub(/:\/\//, "&", line)
    local_urls = gsub(/:\/\/([^\/ @]*@)?(localhost|127\.0\.0\.1)([:\/? ]|$)/, "&", line)
    if ($0 != "" && (!own || all > local_urls)) print
  }' <<<"${fetch}"
  return 0
}

# check_steps <file> <reader lines>: no install step in one file.
check_steps() {
  local found line
  found="$(file_lines "$1" <<<"$2" | strip_helm_comments | commands | install_steps | LC_ALL=C sort -u)"
  while IFS= read -r line; do
    [ -z "${line}" ] || arch_fail install-step "$1 fetches a program when the pod starts: ${line}"
  done <<<"${found}"
}

# tool-images/nothing-read: a definition or the builder is missing, and then no other case is judged.
missing=0
for file in "${definitions[@]}" "${builder}"; do
  [ -f "${file}" ] || { arch_fail nothing-read "${file} is not in the tree"; missing=1; }
done
[ "${missing}" -eq 0 ] || arch_done

# tool-images/unpinned-image
if config="$(arch_read_production_config '^')"; then
  for file in "${definitions[@]}"; do check_definition "${file}" "${config}"; done
else
  arch_fail unpinned-image "there is no configuration file to read the definitions from"
fi

# tool-images/writable-mount
if code="$(arch_read_production_code '^')"; then
  while IFS= read -r line; do
    [ -z "${line}" ] || arch_fail writable-mount "${builder}: a mount of an image volume is not read-only, in ${line}"
  done <<<"$(file_lines "${builder}" <<<"${code}" | writable_mounts)"
else
  arch_fail writable-mount "there is no program source to read the builder from"
  code=""
fi

# tool-images/install-step, with the allowances tool-images/own-program, tool-images/local-probe and tool-images/comment
# (the readers drop comment lines, and strip_helm_comments drops the Helm ones).
controller_files="$(grep -oE '^\./operator/internal/controller/mcpserver[^/:]*\.go:' <<<"${code}" | LC_ALL=C sort -u)"
while IFS= read -r file; do
  file="${file#./}"
  [ -z "${file}" ] || check_steps "${file%:}" "${code}"
done <<<"${controller_files}"
if charts="$(arch_read_chart_files '^')" && [ -f "${chart}/Chart.yaml" ]; then
  templates="$(grep -E "^\./${chart}/templates/[^:]*:[0-9]+:[[:space:]]*kind:[[:space:]]*[\"']?MCPServer[\"']?[[:space:]]*(#.*)?\$" <<<"${charts}" |
    cut -d: -f1 | LC_ALL=C sort -u)"
  while IFS= read -r file; do
    [ -z "${file}" ] || check_steps "${file#./}" "${charts}"
  done <<<"${templates}"
else
  arch_fail install-step "the tool server chart ${chart} is not in the tree, so its templates cannot be checked"
fi

arch_done
