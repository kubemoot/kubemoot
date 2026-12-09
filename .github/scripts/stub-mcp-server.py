#!/usr/bin/env python3
"""A stub MCP server (HTTP+SSE transport) and OpenAI-compatible model server for the native image check.

The check starts the native agent-runtime binary and needs one MCP server and one model server
it can reach without a cluster. This serves two tools over the SSE transport the agent-runtime's
MCP client speaks: GET /sse opens the event stream and announces a per-session message URL, and
POST /message?sessionId=... takes JSON-RPC requests whose answers come back on the stream.
The MCP side implements initialize, ping, tools/list and tools/call, and nothing else.
POST /v1/chat/completions answers a request that offers tools, and 400 otherwise, so the binary's
JSON writing and reading run as they do against a real server. While the conversation holds no
tool result it asks for one call of the offered echo tool with TOOL_ECHO; after that it answers
the canned completion (CHAT_ANSWER, with usage.prompt_tokens CHAT_PROMPT_TOKENS) and logs whether
the tool's result came back; it logs whether the
prompt carried RAG_PASSAGE.
POST /rag/mcp is a retrieval source over the streamable HTTP transport the RagClient speaks
(docs/reference/retrieval-contract.md): initialize, tools/list and tools/call of one tool,
RAG_TOOL, which answers RAG_PASSAGE as its structured passages. Answers are plain JSON; GET and
DELETE on it answer 405, which the transport takes as "no server stream".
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

RAG_TOOL = "docs_search"
RAG_PASSAGE = "NATIVE_RAG_PASSAGE: a degraded crew lacks a ready coordinator."

TOOL_ECHO = "NATIVE_TOOL_ECHO"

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


def rag_answer(request):
    """The JSON-RPC answer of the retrieval source to one request, or None for a notification."""
    if "id" not in request:
        return None
    method = request.get("method")
    params = request.get("params") or {}
    result = None
    if method == "initialize":
        result = {
            "protocolVersion": params.get("protocolVersion", "2025-03-26"),
            "capabilities": {"tools": {"listChanged": False}},
            "serverInfo": {"name": "stub-rag-source", "version": "0.0.0"},
        }
    elif method == "ping":
        result = {}
    elif method == "tools/list":
        result = {"tools": [{"name": RAG_TOOL, "description": "Searches the stub documentation.",
                             "inputSchema": {"type": "object", "properties": {"query": {"type": "string"},
                                                                              "top_k": {"type": "integer"}},
                                             "required": ["query"]}}]}
    elif method == "tools/call" and params.get("name") == RAG_TOOL:
        passages = {"passages": [{"text": RAG_PASSAGE, "score": 0.9, "source": "stub/status.md"}]}
        result = {"content": [{"type": "text", "text": json.dumps(passages)}],
                  "structuredContent": passages, "isError": False}
    if result is None:
        return {"jsonrpc": "2.0", "id": request["id"],
                "error": {"code": -32601, "message": "method not found: " + str(method)}}
    return {"jsonrpc": "2.0", "id": request["id"], "result": result}


def prompt_holds_passage(request):
    """Whether any message of a chat completion request carries the retrieval source's passage."""
    messages = request.get("messages") if isinstance(request, dict) else None
    return any(RAG_PASSAGE in json.dumps(message) for message in (messages or []))


def echo_tool(tools):
    """The name the model is offered the stub's echo tool under (a crew may prefix it), or None."""
    names = [((tool or {}).get("function") or {}).get("name") or "" for tool in tools]
    return next((name for name in names if name.endswith("echo")), None)


def tool_results(request):
    """The tool results the conversation already holds."""
    return [m for m in request.get("messages") or [] if isinstance(m, dict) and m.get("role") == "tool"]


def chat_completion(request):
    """The status and body answering one chat completion request: refused without tools, a call of the echo tool
    while the conversation holds no tool result, then the canned answer."""
    tools = request.get("tools") if isinstance(request, dict) else None
    if not tools:
        return 400, {"error": {"message": "the native check offers tools; this request offered none",
                               "type": "invalid_request_error"}}
    echo = echo_tool(tools)
    if echo and not tool_results(request):
        return 200, {
            "id": "chatcmpl-native-check-tool", "object": "chat.completion", "created": 0,
            "model": request.get("model", "stub"),
            "choices": [{"index": 0, "finish_reason": "tool_calls", "message": {
                "role": "assistant", "content": None,
                "tool_calls": [{"id": "call_native_check", "type": "function",
                                "function": {"name": echo, "arguments": json.dumps({"text": TOOL_ECHO})}}]}}],
            "usage": {"prompt_tokens": CHAT_PROMPT_TOKENS, "completion_tokens": 5,
                      "total_tokens": CHAT_PROMPT_TOKENS + 5},
        }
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

    def answer_rag(self, body):
        try:
            request = json.loads(body)
        except ValueError:
            self.send_error(400)
            return
        reply = rag_answer(request) if isinstance(request, dict) else None
        method = request.get("method") if isinstance(request, dict) else None
        sys.stderr.write(f"stub-rag: {method} answered\n")
        if reply is None:
            self.send_response(202)
            self.send_header("Content-Length", "0")
            self.end_headers()
            return
        self.send_json(200, reply)

    def do_DELETE(self):
        self.send_error(405)

    def do_GET(self):
        if urlparse(self.path).path == "/rag/mcp":
            self.send_error(405)
            return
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
        passage = "yes" if prompt_holds_passage(request) else "no"
        asked = payload["choices"][0]["message"].get("tool_calls") if status == 200 else None
        results = tool_results(request) if isinstance(request, dict) else []
        if asked:
            outcome = "asked for tool " + asked[0]["function"]["name"]
        else:
            echoed = "yes" if any(TOOL_ECHO in json.dumps(m) for m in results) else "no"
            outcome = f"answered after {len(results)} tool results, tool result echoed: {echoed}"
        sys.stderr.write(f"stub-openai: chat completion with {offered} tools offered, answered {status}"
                         f"{' as a stream' if streamed else ''}, retrieved passage in prompt: {passage}, {outcome}\n")
        if streamed:
            self.send_stream(payload)
        else:
            self.send_json(status, payload)

    def send_stream(self, payload):
        """The completion as server-sent chunks: the answer as a delta, then the usage, then [DONE]."""
        choice = payload["choices"][0]
        message = dict(choice["message"])
        if message.get("tool_calls"):
            message["tool_calls"] = [{"index": i, **call} for i, call in enumerate(message["tool_calls"])]
        delta = {**payload, "object": "chat.completion.chunk", "usage": None,
                 "choices": [{"index": 0, "delta": message, "finish_reason": choice["finish_reason"]}]}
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
        if url.path == "/rag/mcp":
            self.answer_rag(body)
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
