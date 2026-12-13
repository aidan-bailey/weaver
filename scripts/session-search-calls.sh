#!/usr/bin/env bash
# Usage: scripts/session-search-calls.sh [-v] <session.jsonl>...   (guide: docs/claude/adding-an-mcp-tool.md)
# Counts, per Claude Code session transcript, the search, read and symbol calls made before the
# session's first edit (Edit, Write or NotebookEdit), the session's subagents included
# (<dir>/<session id>/subagents/*.jsonl beside <dir>/<session id>.jsonl), ordered by timestamp.
# Prints a tab-separated table (session, search, read, symbol; "-" for a session with no edit),
# then the median of each column over the sessions with an edit and "counted N, no edit M".
# -v also prints each counted call to stderr: its class and the first 80 characters of its
# command (or its tool name). A line that is not JSON is skipped, and a transcript that cannot be
# read skips its session with a note on stderr. Needs jq. Reads transcripts and writes nothing.
set -euo pipefail

verbose=0
if [ "${1:-}" = "-v" ]; then
  verbose=1
  shift
fi
if [ "$#" -eq 0 ] || ! command -v jq >/dev/null 2>&1; then
  echo "usage: $0 [-v] <session.jsonl>...   (needs jq on PATH; reads transcripts, writes nothing)" >&2
  exit 2
fi

# One line per tool call of the assistant: timestamp, class, label. The class is edit, symbol,
# search or read, the first that matches; calls of no class are dropped. A word in a command is
# set off by anything but a letter, digit, underscore, dot, slash or dash. Before matching, a
# command loses what only looks like a search or a read: heredoc bodies, the text of an echo or
# printf, the command a pipe feeds (a filter such as "| head" or "| grep -v" works on another
# command's output; that command still counts), and "cat >" or "cat <<", which write a file.
# shellcheck disable=SC2016  # a jq program, not shell
JQ_PROGRAM='
  def word($w): test("(^|[^A-Za-z0-9_./-])(" + $w + ")([^A-Za-z0-9_./-]|$)");
  def bare: gsub("<<-?[ \\t]*(?<q>[\u0027\"]?)(?<d>[A-Za-z_][A-Za-z_0-9]*)\\k<q>[^\\n]*\\n[\\s\\S]*?\\n[ \\t]*\\k<d>(?=\\n|$)"; "<<")
    | gsub("(echo|printf)[ \\t]+(\"[^\"]*\"|\u0027[^\u0027]*\u0027)"; "")
    | gsub("(?<![|])\\|[ \\t]*[A-Za-z0-9_.-]+"; "|")
    | gsub("cat[ \\t]*(>|<<)"; "");
  fromjson? | objects
  | select(.type == "assistant" and .timestamp != null)
  | .timestamp as $t
  | (.message? | objects | .content? | arrays | .[] | objects)
  | select(.type == "tool_use")
  | .name as $n
  | (if $n == "Bash" and ((.input.command? | type) == "string") then .input.command else "" end) as $c
  | ($c | bare) as $b
  | (if $n | test("^(Edit|Write|NotebookEdit)$") then "edit"
     elif $n | test("(get_symbols|find_symbols|find_references)$") then "symbol"
     elif ($n | test("^(Grep|Glob)$|search_code$")) or ($n == "Bash" and ($b | word("rg|grep|find|fd"))) then "search"
     elif ($n | test("^Read$|read_code$")) or ($n == "Bash" and ($b | word("cat|sed|head|tail|less"))) then "read"
     else empty end) as $k
  | [$t, $k, (if $n == "Bash" then $c else $n end | gsub("\\s+"; " ") | .[0:80])]
  | @tsv'

rows=""
counted=0
noedit=0
printf 'session\tsearch\tread\tsymbol\n'
for f in "$@"; do
  dir="${f%.jsonl}"
  name="$(basename "$f" .jsonl)"
  files=("$f")
  if [ -d "$dir/subagents" ]; then
    for sub in "$dir"/subagents/*.jsonl; do
      [ -e "$sub" ] && files+=("$sub")
    done
  fi
  # The ISO timestamps sort as text; the stable sort keeps a message's own order on a tie.
  # Each file is read on its own, line by line, so a line that is not JSON (a live session's
  # half-written last one) is skipped, and an unreadable file skips its session with a note;
  # neither ends the run. (jq -R joins one file's unterminated last line to the next file's first.)
  calls=""
  skip=0
  for part in "${files[@]}"; do
    if ! got="$(jq -rR "$JQ_PROGRAM" -- "$part")"; then
      echo "skipping $name: cannot read $part" >&2
      skip=1
      break
    fi
    [ -n "$got" ] && calls+="$got"$'\n'
  done
  [ "$skip" = 1 ] && continue
  calls="$(printf '%s' "$calls" | LC_ALL=C sort -s -t "$(printf '\t')" -k1,1)"
  # The counts before the first edit (the whole input is read, so the pipe never breaks), then "edit" if the session has one.
  tally="$(printf '%s\n' "$calls" | awk -F'\t' -v v="$verbose" '
    found { next }
    $2 == "edit" { found = 1; next }
    { n[$2]++; line[++k] = $2 "\t" $3 }
    END { if (found && v) for (i = 1; i <= k; i++) print line[i] > "/dev/stderr"
          printf "%d %d %d %s\n", n["search"], n["read"], n["symbol"], found ? "edit" : "none" }')"
  read -r s r y edit <<<"$tally"
  if [ "$edit" != "edit" ]; then
    printf '%s\t-\t-\t-\n' "$name"
    noedit=$((noedit + 1))
    continue
  fi
  printf '%s\t%s\t%s\t%s\n' "$name" "$s" "$r" "$y"
  rows="$rows$s $r $y"$'\n'
  counted=$((counted + 1))
done

median() { # median of column $1 of $rows; the mean of the middle two when the count is even
  printf '%s' "$rows" | awk -v c="$1" '{ print $c }' | sort -n |
    awk '{ v[NR] = $1 } END { if (NR == 0) print "-"; else if (NR % 2) print v[(NR + 1) / 2]; else print (v[NR / 2] + v[NR / 2 + 1]) / 2 }'
}
printf 'median\t%s\t%s\t%s\n' "$(median 1)" "$(median 2)" "$(median 3)"
printf 'counted %d, no edit %d\n' "$counted" "$noedit"
