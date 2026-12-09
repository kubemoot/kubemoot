#!/usr/bin/env python3
"""A stub MCP server (HTTP+SSE transport) and OpenAI-compatible model server for the native image check.

The check starts the native agent-runtime binary and needs one MCP server and one model server
it can reach without a cluster. This serves two tools over the SSE transport the agent-runtime's
MCP client speaks: GET /sse opens the event stream and announces a per-session message URL, and
POST /message?sessionId=... takes JSON-RPC requests whose answers come back on the stream.
The MCP side implements initialize, ping, tools/list and tools/call, and nothing else.
POST /v1/chat/completions answers one canned chat completion (CHAT_ANSWER, with
usage.prompt_tokens CHAT_PROMPT_TOKENS) when the request offers tools, and 400 otherwise, so the
binary's JSON writing and reading run as they do against a real server.
GET /ready answers 200 once the server accepts connections, for a caller to wait on.

Usage: stub-mcp-server.py PORT      (listens on 127.0.0.1)
Standard library only.
"""
import json
import queue
import sys
import threading
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

TOOLS = [
    {
        "name": "echo",
        "description": "Returns the text it is given.",
        "inputSchema": {
            "type": "object",
            "properties": {"text": {"type": "string", "description": "Text to return"}},
            "required": ["text"],
        },
    },
    {
        "name": "list_pods",
        "description": "Returns a fixed pod list as YAML.",
        "inputSchema": {
            "type": "object",
            "properties": {"namespace": {"type": "string", "description": "Namespace"}},
        },
    },
]

CHAT_ANSWER = "NATIVE_CHAT_OK"
CHAT_PROMPT_TOKENS = 42

PODS_YAML = "- name: web-1\n  ready: true\n- name: web-2\n  ready: false\n"

SESSIONS = {}
LOCK = threading.Lock()


def call_tool(params):
    """The content a tools/call answer carries."""
    name = params.get("name")
    args = params.get("arguments") or {}
    if name == "echo":
        return {"content": [{"type": "text", "text": str(args.get("text", ""))}], "isError": False}
    if name == "list_pods":
        return {"content": [{"type": "text", "text": PODS_YAML}], "isError": False}
    return {"content": [{"type": "text", "text": "unknown tool " + str(name)}], "isError": True}


def answer(request):
    """The JSON-RPC answer to one request, or None for a notification."""
    if "id" not in request:
        return None
    method = request.get("method")
    params = request.get("params") or {}
    result = None
    if method == "initialize":
        result = {
            "protocolVersion": params.get("protocolVersion", "2024-11-05"),
            "capabilities": {"tools": {"listChanged": False}},
            "serverInfo": {"name": "stub-mcp-server", "version": "0.0.0"},
        }
    elif method == "ping":
        result = {}
    elif method == "tools/list":
        result = {"tools": TOOLS}
    elif method == "tools/call":
        result = call_tool(params)
    if result is None:
        return {"jsonrpc": "2.0", "id": request["id"],
                "error": {"code": -32601, "message": "method not found: " + str(method)}}
    return {"jsonrpc": "2.0", "id": request["id"], "result": result}


def chat_completion(request):
    """The status and body answering one chat completion request: the canned answer only when tools are offered."""
    tools = request.get("tools") if isinstance(request, dict) else None
    if not tools:
        return 400, {"error": {"message": "the native check offers tools; this request offered none",
                               "type": "invalid_request_error"}}
    return 200, {
        "id": "chatcmpl-native-check",
        "object": "chat.completion",
        "created": 0,
        "model": request.get("model", "stub"),
        "choices": [{
            "index": 0,
            "message": {"role": "assistant", "content": CHAT_ANSWER},
            "finish_reason": "stop",
        }],
        "usage": {"prompt_tokens": CHAT_PROMPT_TOKENS, "completion_tokens": 3,
                  "total_tokens": CHAT_PROMPT_TOKENS + 3},
    }


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):
        sys.stderr.write("stub-mcp-server: " + (fmt % args) + "\n")

    def do_GET(self):
        if urlparse(self.path).path == "/ready":
            body = b"ok"
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        if urlparse(self.path).path != "/sse":
            self.send_error(404)
            return
        session = uuid.uuid4().hex
        events = queue.Queue()
        with LOCK:
            SESSIONS[session] = events
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()
        try:
            self.wfile.write(f"event: endpoint\ndata: /message?sessionId={session}\n\n".encode())
            self.wfile.flush()
            while True:
                try:
                    message = events.get(timeout=15)
                except queue.Empty:
                    self.wfile.write(b": keep-alive\n\n")
                    self.wfile.flush()
                    continue
                self.wfile.write(f"event: message\ndata: {json.dumps(message)}\n\n".encode())
                self.wfile.flush()
        except (BrokenPipeError, ConnectionResetError):
            pass
        finally:
            with LOCK:
                SESSIONS.pop(session, None)

    def send_json(self, status, payload):
        body = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def answer_chat(self, body):
        try:
            request = json.loads(body)
        except ValueError:
            self.send_error(400)
            return
        status, payload = chat_completion(request)
        offered = len(request.get("tools") or []) if isinstance(request, dict) else 0
        streamed = status == 200 and request.get("stream") is True
        sys.stderr.write(f"stub-openai: chat completion with {offered} tools offered, answered {status}"
                         f"{' as a stream' if streamed else ''}\n")
        if streamed:
            self.send_stream(payload)
        else:
            self.send_json(status, payload)

    def send_stream(self, payload):
        """The completion as server-sent chunks: the answer as a delta, then the usage, then [DONE]."""
        choice = payload["choices"][0]
        delta = {**payload, "object": "chat.completion.chunk", "usage": None,
                 "choices": [{"index": 0, "delta": choice["message"], "finish_reason": choice["finish_reason"]}]}
        usage = {**payload, "object": "chat.completion.chunk", "choices": []}
        body = "".join(f"data: {json.dumps(chunk)}\n\n" for chunk in (delta, usage)) + "data: [DONE]\n\n"
        data = body.encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_POST(self):
        url = urlparse(self.path)
        session = (parse_qs(url.query).get("sessionId") or [""])[0]
        with LOCK:
            events = SESSIONS.get(session)
        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length)
        if url.path == "/v1/chat/completions":
            self.answer_chat(body)
            return
        if url.path != "/message" or events is None:
            self.send_error(404)
            return
        try:
            request = json.loads(body)
        except ValueError:
            self.send_error(400)
            return
        reply = answer(request) if isinstance(request, dict) else None
        if reply is not None:
            events.put(reply)
        self.send_response(202)
        self.send_header("Content-Length", "0")
        self.end_headers()


def main(argv):
    if len(argv) != 2 or not argv[1].isdigit():
        sys.stderr.write("usage: stub-mcp-server.py PORT\n")
        return 64
    server = ThreadingHTTPServer(("127.0.0.1", int(argv[1])), Handler)
    server.daemon_threads = True
    server.serve_forever()
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
