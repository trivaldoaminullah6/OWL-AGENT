#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT_DIR="${ROOT_DIR}/internal/acp/testdata"
mkdir -p "${OUT_DIR}"

echo "Capturing agy --version, agy models, and agy usage --json..."
agy --version > "${OUT_DIR}/agy_version.txt"
agy models | tr '\r' '\n' | sed -E 's/^[^a-zA-Z0-9]*Fetching available models\.\.\.\s*//g' | awk 'NF' > "${OUT_DIR}/models.txt"
agy usage --json > "${OUT_DIR}/usage.json"

echo "Capturing live agy acp protocol fixtures..."
python3 - "${OUT_DIR}" <<'PY'
import json
import os
import select
import signal
import subprocess
import sys
import time

out_dir = sys.argv[1]

proc = subprocess.Popen(
    ["agy", "acp"],
    stdin=subprocess.PIPE,
    stdout=subprocess.PIPE,
    stderr=subprocess.PIPE,
    text=True,
    bufsize=1,
    start_new_session=True,
)
pgid = os.getpgid(proc.pid)

def cleanup():
    try:
        if proc.stdin and not proc.stdin.closed:
            proc.stdin.close()
    except Exception:
        pass
    try:
        proc.wait(timeout=1.5)
    except Exception:
        pass
    try:
        os.killpg(pgid, signal.SIGTERM)
        time.sleep(0.2)
        os.killpg(pgid, signal.SIGKILL)
    except ProcessLookupError:
        pass

def send(obj):
    line = json.dumps(obj)
    proc.stdin.write(line + "\n")
    proc.stdin.flush()

def read_until(target_id, timeout=30.0, on_server_req=None):
    end = time.time() + timeout
    collected = []
    while time.time() < end:
        r, _, _ = select.select([proc.stdout], [], [], max(0.05, end - time.time()))
        if not r:
            continue
        line = proc.stdout.readline()
        if not line:
            break
        line = line.rstrip("\n")
        if not line:
            continue
        collected.append(line)
        msg = json.loads(line)
        if "method" in msg and "id" in msg:
            if on_server_req:
                on_server_req(msg)
        elif "id" in msg and msg["id"] == target_id:
            t2 = time.time() + 0.35
            while time.time() < t2:
                r2, _, _ = select.select([proc.stdout], [], [], 0.1)
                if not r2:
                    break
                l2 = proc.stdout.readline()
                if not l2:
                    break
                l2 = l2.rstrip("\n")
                if l2:
                    collected.append(l2)
            break
    return collected

try:
    send({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": 1, "clientCapabilities": {}, "clientInfo": {"name": "owl-capture", "version": "0.0.1"}}})
    init_lines = read_until(1, timeout=15.0)
    with open(os.path.join(out_dir, "initialize.json"), "w") as f:
        f.write(init_lines[-1] + "\n")

    send({"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": {"cwd": os.getcwd(), "mcpServers": []}})
    new_lines = read_until(2, timeout=15.0)
    with open(os.path.join(out_dir, "session_new.json"), "w") as f:
        for l in new_lines:
            f.write(l + "\n")
    sid = None
    for l in new_lines:
        m = json.loads(l)
        if m.get("id") == 2 and "result" in m:
            sid = m["result"]["sessionId"]

    send({"jsonrpc": "2.0", "id": 3, "method": "session/set_config_option", "params": {"sessionId": sid, "configId": "model", "value": "gemini-4-carbon-low"}})
    read_until(3, timeout=10.0)

    send({"jsonrpc": "2.0", "id": 4, "method": "session/list", "params": {}})
    list_lines = read_until(4, timeout=10.0)
    with open(os.path.join(out_dir, "session_list.json"), "w") as f:
        f.write(list_lines[-1] + "\n")

    send({"jsonrpc": "2.0", "id": 5, "method": "session/prompt", "params": {"sessionId": sid, "prompt": [{"type": "text", "text": "Reply with exactly: CAPTURE_OK"}]}})
    prompt_lines = read_until(5, timeout=30.0)
    with open(os.path.join(out_dir, "session_prompt_stream.jsonl"), "w") as f:
        for l in prompt_lines:
            f.write(l + "\n")

    perm_saved = False
    def handle_perm(req):
        global perm_saved
        if not perm_saved:
            with open(os.path.join(out_dir, "permission_request.json"), "w") as f:
                f.write(json.dumps(req) + "\n")
            perm_saved = True
        send({"jsonrpc": "2.0", "method": "session/cancel", "params": {"sessionId": sid}})
        send({"jsonrpc": "2.0", "id": req["id"], "result": {"outcome": {"outcome": "cancelled"}}})

    send({"jsonrpc": "2.0", "id": 6, "method": "session/prompt", "params": {"sessionId": sid, "prompt": [{"type": "text", "text": "Use your bash/run_command tool to run: curl -I https://example.com. Do not explain, call the tool now."}]}})
    cancel_lines = read_until(6, timeout=35.0, on_server_req=handle_perm)
    with open(os.path.join(out_dir, "session_cancel_stream.jsonl"), "w") as f:
        for l in cancel_lines:
            f.write(l + "\n")

    # Probe session/load and session/resume on an existing session from session/list
    sessions = json.loads(list_lines[-1]).get("result", {}).get("sessions", [])
    probe_sid = sessions[0]["sessionId"] if sessions else sid
    send({"jsonrpc": "2.0", "id": 7, "method": "session/load", "params": {"sessionId": probe_sid, "cwd": os.getcwd(), "mcpServers": []}})
    load_lines = read_until(7, timeout=15.0)
    with open(os.path.join(out_dir, "session_load.json"), "w") as f:
        for l in load_lines:
            f.write(l + "\n")

    send({"jsonrpc": "2.0", "id": 8, "method": "session/resume", "params": {"sessionId": probe_sid, "cwd": os.getcwd(), "mcpServers": []}})
    resume_lines = read_until(8, timeout=15.0)
    with open(os.path.join(out_dir, "session_resume.json"), "w") as f:
        for l in resume_lines:
            f.write(l + "\n")
finally:
    cleanup()
PY
echo "Capture complete in ${OUT_DIR}"
