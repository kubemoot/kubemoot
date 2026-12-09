#!/usr/bin/env bash
# starts the runtime against a stub MCP server
stub_port=9
export KUBEMOOT_RAG_SOURCES_0__ENDPOINT="http://127.0.0.1:${stub_port}/rag"
