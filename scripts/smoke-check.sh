#!/usr/bin/env bash
# smoke-check.sh — an operator check of a Cairnbook install (CONTRIBUTING.md).
#
# Local checks: the cairnbook binary is found and prints its version, and cairnbook doctor runs
# when the binary lists it. Server checks, when --server is given: GET /healthz answers;
# an unauthenticated call to the agent API is refused; an authenticated call is accepted;
# and cairnbook mcp starts and answers initialize and tools/list.
#
# What it changes: no task or project data. It creates no project, and writes no file but a named
# pipe in a temporary directory for the mcp check, removed when that check ends. An
# authenticated call that the server accepts sets last_used_at on that key, at most once a
# minute per key. That is the one write this script can cause.
#
# cairnbook doctor makes that same authenticated call as its reach check whenever it finds a
# key, and it finds one in CAIRNBOOK_API_KEY or in ~/.config/cairnbook/client.env. So a run without
# CAIRNBOOK_API_KEY set can still make the call, when client.env holds a key. The script's own
# key and mcp checks read CAIRNBOOK_API_KEY only, so they then report SKIP.
#
# doctor sends that call, with the key, to the server --server names. Without --server it is
# not a local check: it sends the call and the key to the server that CAIRNBOOK_SERVER in the
# environment names, or else the server key of the nearest .cairnbook.toml.
#
# cairnbook doctor checks the project, the server and the key, then calls the server, and it
# fails on any of them. Run outside a project directory, with no --server and no server in a
# .cairnbook.toml, or with no key in CAIRNBOOK_API_KEY or client.env, the doctor line is FAIL
# even when the binary is sound. --help names each cause and how to read it.
#
# The script sends its key only in an Authorization header, read from CAIRNBOOK_API_KEY, never
# a flag, so the key stays out of the shell history and the process list.
#
# The --server URL goes into curl's argument list, which any local user can read through ps. So
# the URL may not carry credentials: a value with userinfo (https://user:pass@host) is refused as
# a usage error, exit 2, and the message does not echo any part of the value.
#
# Usage:
#   CAIRNBOOK_API_KEY=cairnbook_... scripts/smoke-check.sh [--bin PATH] [--server URL]
#
# Exits 0 when no check failed, 1 when one did, 2 for a usage error. Each check prints one
# PASS, FAIL or SKIP line, and a summary line closes the run. The script runs on the bash
# that ships with macOS (3.2) as well as on Linux.

set -euo pipefail

usage() {
  cat <<'EOF'
Usage: scripts/smoke-check.sh [--bin PATH] [--server URL]

  --bin PATH     The cairnbook binary to check (default: cairnbook, found on PATH).
  --server URL   The server's base URL, http:// or https://. It may not carry userinfo
                 (user:pass@), because the URL shows in the process list. Enables the server checks:
                   healthz   GET /healthz answers 200 with status ok.
                   refused   POST /v1/agent/task_current with no key is refused, 401.
                   key       POST /v1/agent/task_current with CAIRNBOOK_API_KEY is accepted: the
                             server answers 400 with kind invalid. The call names no project,
                             so the server refuses it before it reads anything. That answer
                             shows the key was accepted. A key is needed; without one the
                             check is skipped.
                   mcp       cairnbook mcp starts and answers initialize and tools/list. It needs
                             CAIRNBOOK_API_KEY, since cairnbook mcp will not start without a key.
  --help         Show this help.

Local checks, always run: binary (the file is found), version (it prints "cairnbook ..."), and
doctor (cairnbook doctor, when cairnbook help lists it; exit 0 is PASS, and a failing line is printed).

doctor is not only local. When it finds a key, its reach check calls a server with that key:
the server --server names, or, without --server, the one CAIRNBOOK_SERVER in the environment
names, or else the server key of the nearest .cairnbook.toml. So a run with no --server still
sends the key to that server. Run the script where you mean that server to be called.

doctor needs a project directory, a server and a key. When any of its checks fails, doctor exits 1,
and the doctor line is FAIL, with each failing doctor line in the detail. Read the first word of each:

  project  No project. doctor finds it from CAIRNBOOK_PROJECT, or from the nearest .cairnbook.toml,
           searched upward from CLAUDE_PROJECT_DIR when that is set and otherwise from the working
           directory. A broken .cairnbook.toml fails the same way.
  server   No server. --server sets it for doctor, as CAIRNBOOK_SERVER. Without --server, doctor
           reads the server key of the nearest .cairnbook.toml.
  key      No key: CAIRNBOOK_API_KEY is not set and ~/.config/cairnbook/client.env holds none, or
           that file can be read by other users.
  reach    The server did not answer, refused the key, or is not a Cairnbook server. It is skipped,
           not failed, when the server or key line fails.

A project, server or key line is about where and how the script ran, not about the binary. Run
the script from inside the project, with --server and a key, and on a sound install those lines
pass. Outside a project with no --server, both project and server fail.

Environment:
  CAIRNBOOK_API_KEY  The API key. The script's key and mcp checks read it from the environment
                 only. cairnbook doctor and cairnbook mcp also read ~/.config/cairnbook/client.env when
                 CAIRNBOOK_API_KEY is not set. So doctor may make its reach call, and cairnbook mcp
                 may start, with a key these two checks do not see; they then report SKIP.

The API key is never printed. The output is one PASS, FAIL or SKIP line per check, then a
summary line.

Exit: 0 when no check failed, 1 when one did, 2 for a usage error.
EOF
}

# usage_error prints a message to stderr and exits 2. The message names no value that the
# operator passed, so a mistyped URL or key is not echoed into a log.
usage_error() {
  echo "smoke-check: $1 (see --help)" >&2
  exit 2
}

BIN="cairnbook"
SERVER=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    --bin)
      [ "$#" -ge 2 ] || usage_error "--bin needs a path"
      BIN="$2"
      shift 2
      ;;
    --server)
      [ "$#" -ge 2 ] || usage_error "--server needs a URL"
      SERVER="$2"
      shift 2
      ;;
    --key|--key=*)
      # Both forms are refused by name. The argument itself is never echoed, since it may be a key.
      usage_error "the key is not a flag: set CAIRNBOOK_API_KEY in the environment"
      ;;
    --help|-h)
      usage
      exit 0
      ;;
    *)
      # No value is printed here: an unknown argument may be a mistyped key.
      usage_error "unknown argument"
      ;;
  esac
done

if [ -n "$SERVER" ]; then
  # A trailing slash would double in the paths, so it goes. The URL is not echoed: it may hold
  # credentials, and the messages below never name it.
  SERVER="${SERVER%/}"
  case "$SERVER" in
    http://*|https://*) ;;
    *) usage_error "--server needs an http:// or https:// URL" ;;
  esac
  # Userinfo is refused, not passed on a -K - config: the URL is in curl's argument list, which
  # ps shows to any local user, and a smoke check has no need for URL credentials. The authority
  # is what lies between :// and the next /, ? or #. Any @ in it makes what precedes it userinfo,
  # and so does an encoded one (%40), which is refused too in case a parser decodes it. An @ in
  # the path or query is not userinfo and stays accepted. A backslash does not end the authority,
  # so a value some parsers read as userinfo is refused rather than guessed at.
  server_rest="${SERVER#*://}"
  server_authority="${server_rest%%[/?#]*}"
  case "$server_authority" in
    *@*|*%40*) usage_error "--server must not carry credentials (userinfo): they would show in the process list" ;;
  esac
  # cairnbook reads the server from CAIRNBOOK_SERVER, so doctor and mcp check the same one.
  export CAIRNBOOK_SERVER="$SERVER"
fi

KEY="${CAIRNBOOK_API_KEY:-}"
# MCP_WAIT is how long, in seconds, the mcp check waits for both replies; the curl checks wait 5.
MCP_WAIT=5
PASSED=0
FAILED=0
SKIPPED=0

# report STATUS NAME DETAIL counts one check and prints its line.
report() {
  case "$1" in
    PASS) PASSED=$((PASSED + 1)) ;;
    FAIL) FAILED=$((FAILED + 1)) ;;
    SKIP) SKIPPED=$((SKIPPED + 1)) ;;
  esac
  printf '%-4s  %-8s %s\n' "$1" "$2" "$3"
}

# ---- local checks -------------------------------------------------------------------------

BIN_PATH="$(command -v "$BIN" 2>/dev/null || true)"
if [ -z "$BIN_PATH" ]; then
  report FAIL binary "no cairnbook binary at '$BIN': install it, or pass --bin PATH"
  report SKIP version "no binary to ask"
  report SKIP doctor "no binary to ask"
else
  report PASS binary "found at $BIN_PATH"

  version_out="$("$BIN_PATH" version 2>&1 || true)"
  case "$version_out" in
    cairnbook\ *) report PASS version "${version_out%%$'\n'*}" ;;
    *) report FAIL version "the binary did not print 'cairnbook <version>': ${version_out%%$'\n'*}" ;;
  esac

  # doctor runs only when the binary lists it. help is read-only and prints to stdout.
  help_out="$("$BIN_PATH" help 2>/dev/null || true)"
  if grep -q '^  doctor ' <<< "$help_out"; then
    doctor_rc=0
    doctor_out="$("$BIN_PATH" doctor 2>&1)" || doctor_rc=$?
    case "$doctor_rc" in
      0)
        report PASS doctor "exit 0: no check failed"
        ;;
      1)
        # The failing lines, joined on one line for the report.
        fails="$(awk '$2 == "fail"' <<< "$doctor_out" | tr '\n' ';')"
        # A project, server or key line is about where and how the script ran: say so.
        where=""
        if awk '$2 == "fail" && ($1 == "project" || $1 == "server" || $1 == "key") { found = 1 } END { exit !found }' <<< "$doctor_out"; then
          where=" (a project, server or key line is about where and how this ran, not the binary: see --help)"
        fi
        report FAIL doctor "exit 1: ${fails:-no failing line was printed}$where"
        ;;
      *)
        report FAIL doctor "exit $doctor_rc"
        ;;
    esac
  else
    report SKIP doctor "this binary does not list a doctor verb"
  fi
fi

# ---- server checks ------------------------------------------------------------------------

if [ -z "$SERVER" ]; then
  report SKIP healthz "no --server given"
  report SKIP refused "no --server given"
  report SKIP key "no --server given"
  report SKIP mcp "no --server given"
else
  CURL_PATH="$(command -v curl 2>/dev/null || true)"
  if [ -z "$CURL_PATH" ]; then
    report FAIL healthz "curl is not installed; the server checks need it"
    report SKIP refused "curl is not installed"
    report SKIP key "curl is not installed"
  else
    # Each call below prints the body, then a line with the status code. The code is 000 when
    # no answer came, such as a server that is down.
    resp="$(curl -sS --max-time 5 -w '\n%{http_code}' "$SERVER/healthz" 2>/dev/null || true)"
    code="${resp##*$'\n'}"
    body="${resp%$'\n'*}"
    if [ "$code" = "200" ] && [[ "$body" == *'"status":"ok"'* ]]; then
      report PASS healthz "GET /healthz answered 200 with status ok"
    elif [ "$code" = "000" ]; then
      report FAIL healthz "no answer from the server: it is down, or the URL is wrong"
    else
      report FAIL healthz "GET /healthz answered $code, not 200 with status ok"
    fi

    # refused: a call to the agent API with no Authorization header. The server must answer 401
    # before it reads the body, and the call writes nothing.
    resp="$(curl -sS --max-time 5 -X POST -w '\n%{http_code}' "$SERVER/v1/agent/task_current" 2>/dev/null || true)"
    code="${resp##*$'\n'}"
    body="${resp%$'\n'*}"
    if [ "$code" = "401" ] && [[ "$body" == *'"kind":"unauthenticated"'* ]]; then
      report PASS refused "POST /v1/agent/task_current with no key answered 401 unauthenticated"
    elif [ "$code" = "000" ]; then
      report FAIL refused "no answer from the server"
    else
      report FAIL refused "POST /v1/agent/task_current with no key answered $code, not 401 unauthenticated"
    fi

    # key: the same call with the key, in a config read from stdin, so the key is never in the
    # process list. The key's shape is checked first, so a value that would break the config is
    # refused without being sent.
    if [ -z "$KEY" ]; then
      report SKIP key "CAIRNBOOK_API_KEY is not set, and the script reads the key from it only, so it made no authenticated call; cairnbook doctor may still use ~/.config/cairnbook/client.env"
    else
      # A key issued before the rename starts with cairn_ and is still accepted (LegacyKeyPrefix).
      key_shape='^cairn(book)?_[A-Za-z0-9_-]+$'
      if ! [[ "$KEY" =~ $key_shape ]]; then
        report FAIL key "CAIRNBOOK_API_KEY is not a Cairnbook key: a Cairnbook key starts with cairnbook_ (or cairn_, if it was issued before the rename) and holds letters, digits, _ and -"
      else
        resp="$(printf '%s\n' "header = \"Authorization: Bearer $KEY\"" \
          | curl -sS --max-time 5 -K - -X POST -w '\n%{http_code}' "$SERVER/v1/agent/task_current" 2>/dev/null || true)"
        code="${resp##*$'\n'}"
        body="${resp%$'\n'*}"
        kind="$(sed -n 's/.*"kind":"\([a-z_]*\)".*/\1/p' <<< "$body")"
        if [ "$code" = "000" ]; then
          report FAIL key "no answer from the server"
        elif [ "$code" = "401" ] || [ "$code" = "403" ]; then
          report FAIL key "the server refused the key ($code ${kind:-no kind}): check CAIRNBOOK_API_KEY, and whether the key was revoked"
        elif [ "$code" = "400" ] && [ "$kind" = "invalid" ]; then
          report PASS key "the key was accepted: the call named no project, so the server refused it before any read (400, kind invalid)"
        else
          report FAIL key "POST /v1/agent/task_current with the key answered $code (kind ${kind:-none}), not 400 with kind invalid"
        fi
      fi
    fi
  fi

  # mcp: cairnbook mcp is started with the server set, and sent initialize and tools/list. It makes
  # no server call for either, so this check also writes nothing. It needs a key to start.
  if [ -z "$BIN_PATH" ]; then
    report SKIP mcp "no binary to ask"
  elif [ -z "$KEY" ]; then
    report SKIP mcp "CAIRNBOOK_API_KEY is not set, and the script reads the key from it only; cairnbook mcp may still start with ~/.config/cairnbook/client.env"
  else
    init='{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"smoke-check","version":"1"}}}'
    inited='{"jsonrpc":"2.0","method":"notifications/initialized"}'
    list='{"jsonrpc":"2.0","id":2,"method":"tools/list"}'
    # The input is held open until both replies arrive, or for at most MCP_WAIT seconds. The MCP
    # SDK ends the session when stdin closes, and a reply still in flight is then lost, so a bare
    # pipe gets no answer, and a fixed wait fails a sound install on a slow host. The requests go
    # through a named pipe in a temporary directory, removed when the check ends; bash 3.2 has no
    # coproc.
    mcp_dir="$(mktemp -d "${TMPDIR:-/tmp}/smoke-check.XXXXXX")"
    trap 'rm -rf "$mcp_dir"' EXIT
    mkfifo "$mcp_dir/in"
    "$BIN_PATH" mcp < "$mcp_dir/in" > "$mcp_dir/out" 2>&1 &
    mcp_pid=$!
    exec 3> "$mcp_dir/in"
    # In a subshell, so a binary that exits early costs a SIGPIPE there, not the script.
    ( printf '%s\n' "$init" "$inited" "$list" >&3 ) 2>/dev/null || true
    mcp_ticks=0
    while [ "$mcp_ticks" -lt $((MCP_WAIT * 10)) ]; do
      if grep -q '"serverInfo"' "$mcp_dir/out" && grep -q '"tools"' "$mcp_dir/out"; then
        break
      fi
      if ! kill -0 "$mcp_pid" 2>/dev/null; then
        break
      fi
      sleep 0.1
      mcp_ticks=$((mcp_ticks + 1))
    done
    exec 3>&-
    # Closing stdin ends the session. A binary that ignores it is stopped after a second.
    mcp_ticks=0
    while kill -0 "$mcp_pid" 2>/dev/null && [ "$mcp_ticks" -lt 10 ]; do
      sleep 0.1
      mcp_ticks=$((mcp_ticks + 1))
    done
    kill "$mcp_pid" 2>/dev/null || true
    wait "$mcp_pid" 2>/dev/null || true
    mcp_out="$(cat "$mcp_dir/out")"
    rm -rf "$mcp_dir"
    trap - EXIT
    if grep -q '"serverInfo"' <<< "$mcp_out" && grep -q '"name":"cairnbook"' <<< "$mcp_out" && grep -q '"tools"' <<< "$mcp_out"; then
      report PASS mcp "cairnbook mcp answered initialize and tools/list"
    else
      report FAIL mcp "cairnbook mcp did not answer initialize and tools/list within ${MCP_WAIT}s: ${mcp_out%%$'\n'*}"
    fi
  fi
fi

echo "smoke-check: $PASSED passed, $FAILED failed, $SKIPPED skipped"
if [ "$FAILED" -ne 0 ]; then
  exit 1
fi
exit 0
