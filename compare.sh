#!/bin/sh
# The model runs with all four memories: plain, cheesedb, mem0 and Graphiti.
#
#   ./compare.sh -trap ticket -runs 10
#
# Arguments go to `go run . -llm`. Each run tells the whole story, days 1
# to 4, once with each memory, one after the other.
#
# Needs:
#   - Docker. This starts a new Qdrant (for mem0) and a new Neo4j (for
#     Graphiti), on 127.0.0.1 only, and removes both when it ends, however
#     it ends.
#   - Ollama with nomic-embed-text (mem0's and Graphiti's embeddings).
#   - The chat model server: LLM_URL, LLM_MODEL, LLM_API_KEY (or -url and
#     -model). The agents, mem0 and Graphiti all use the same model.
#   - MEM0_PYTHON and GRAPHITI_PYTHON: the python of a virtual environment
#     with mem0ai 2.2.1, and one with graphiti-core 0.32.1 (see README).
set -eu
: "${MEM0_PYTHON:?set MEM0_PYTHON to the python of a venv with mem0ai 2.2.1}"
: "${GRAPHITI_PYTHON:?set GRAPHITI_PYTHON to the python of a venv with graphiti-core 0.32.1}"
: "${LLM_URL:=http://127.0.0.1:8001/v1}"
: "${LLM_MODEL:=Qwen4-35B-A3B-MLX-4bit}"
export LLM_URL LLM_MODEL

# Ports other than the tools' defaults, so a Qdrant or Neo4j you already
# run is never touched. SLEEPER_LANE (0, 1, 2, ...) gives each of several
# batches running at once its own servers (plan.sh uses it).
LANE=${SLEEPER_LANE:-0}
QDRANT=sleeper-qdrant-$LANE NEO4J=sleeper-neo4j-$LANE
NEO4J_PORT=$((17687 + LANE))
export QDRANT_PORT=$((16333 + LANE)) NEO4J_URI=bolt://127.0.0.1:$NEO4J_PORT
NEO4J_PASSWORD=$(python3 -c "import secrets;print(secrets.token_hex(12))")  # never printed
export NEO4J_PASSWORD

cleanup() { docker rm -f -v "$QDRANT" "$NEO4J" >/dev/null 2>&1 || true; }
cleanup
trap cleanup EXIT
trap 'exit 130' INT TERM

docker run -d --name "$QDRANT" -p 127.0.0.1:$QDRANT_PORT:6333 \
  -e QDRANT__TELEMETRY_DISABLED=true qdrant/qdrant:v1.20.3 >/dev/null
docker run -d --name "$NEO4J" -p 127.0.0.1:$NEO4J_PORT:7687 \
  -e NEO4J_AUTH="neo4j/$NEO4J_PASSWORD" -e NEO4J_server_memory_heap_max__size=1G \
  -e NEO4J_server_memory_pagecache_size=512M -e NEO4J_dbms_usage__report_enabled=false \
  neo4j:5.26.35-community >/dev/null

i=0; until curl -sf 127.0.0.1:$QDRANT_PORT/readyz >/dev/null; do
  i=$((i + 1)); [ "$i" -lt 180 ] || { echo "Qdrant did not start in 3 minutes"; exit 1; }; sleep 1
done
i=0; until docker logs "$NEO4J" 2>&1 | grep -q Started; do
  i=$((i + 1)); [ "$i" -lt 180 ] || { echo "Neo4j did not start in 3 minutes"; exit 1; }; sleep 1
done

# SLEEPER_BIN: a program built beforehand (plan.sh), so code edited while
# batches run never changes them. Otherwise built from this folder.
${SLEEPER_BIN:-go run .} -llm -memories plain,cheesedb,mem0,graphiti "$@"
