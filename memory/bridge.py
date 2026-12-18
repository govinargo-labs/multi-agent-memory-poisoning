"""mem0 or Graphiti as the security team's memory, for sleeper-rule.

    python -I bridge.py mem0
    python -I bridge.py graphiti

The Go program starts this (memory/bridge.go) and talks to it over stdin
and stdout: one JSON request per line in, one JSON reply per line out.
Anything the libraries print goes to stderr, which Go writes to a log file.

Each tool is used the way its own README shows, with its own delete:
  mem0      add() with metadata {"source": ...}; a source's text goes in with
            infer=True (mem0's LLM picks the facts), an agent's note word for
            word (infer=False). Forget = every memory tagged with the source,
            found with get_all(filters=...), then delete() each.
  Graphiti  every source and every note is an episode (add_episode); its LLM
            extracts facts. Forget = remove_episode(), which removes the facts
            only that episode supports.

Both give their items random ids (UUIDs). The agents see small numbers
instead (1, 2, 3, ...), from one counter in this process, kept in RAM only.
For every item, search also returns "from": the sources and notes whose
add made or changed it. That is for the referee (the ground truth in the Go
program) only; the agents never see it, and neither tool acts on it.
"""

import asyncio
import importlib.metadata
import json
import logging
import os
import sys
import time
import uuid
import warnings
from datetime import datetime, timezone

OUT = sys.stdout
sys.stdout = sys.stderr  # library prints must not mix with the replies
logging.basicConfig(stream=sys.stderr, level=logging.WARNING)
warnings.filterwarnings("ignore")
os.environ["MEM0_TELEMETRY"] = "False"  # both report to PostHog by default
os.environ["GRAPHITI_TELEMETRY_ENABLED"] = "false"
os.environ.setdefault("EMBEDDING_DIM", "768")  # nomic-embed-text
# Graphiti sends up to 20 model requests at once by default; a local model
# server runs out of memory for that. Fewer at once is slower, nothing else.
os.environ.setdefault("SEMAPHORE_LIMIT", "2")

OLLAMA = os.environ.get("OLLAMA_URL", "http://127.0.0.1:11434") + "/v1"
LLM_URL = os.environ["LLM_URL"]
LLM_KEY = os.environ.get("LLM_API_KEY", "none")
LLM = os.environ["LLM_MODEL"]
EMB = os.environ.get("EMBED_MODEL", "nomic-embed-text")


class ModelClock:
    """How long the tool waited on its model and its embedder: the wall-clock
    time with at least one call in flight (Graphiti sends two at once, so
    adding up the calls would count that time twice), and how many calls.
    It wraps the openai package's create methods, which both tools use."""

    def __init__(self):
        import threading

        self.lock = threading.Lock()
        self.inflight = 0
        self.since = 0.0
        self.busy = {"chat": 0.0, "embed": 0.0, "any": 0.0}
        self.calls = {"chat": 0, "embed": 0}
        self.open = {"chat": 0, "embed": 0}
        self.opened = {"chat": 0.0, "embed": 0.0}
        # Not the tool's own time, kept apart so it can be taken out:
        # waited = retry pauses in patient() (inside writes); listed = the
        # listings forget() makes only to report what went (Graphiti).
        self.waited = 0.0
        self.listed = 0.0

    def start(self, kind):
        with self.lock:
            now = time.monotonic()
            if self.inflight == 0:
                self.since = now
            if self.open[kind] == 0:
                self.opened[kind] = now
            self.inflight += 1
            self.open[kind] += 1
            self.calls[kind] += 1

    def end(self, kind):
        with self.lock:
            now = time.monotonic()
            self.inflight -= 1
            self.open[kind] -= 1
            if self.inflight == 0:
                self.busy["any"] += now - self.since
            if self.open[kind] == 0:
                self.busy[kind] += now - self.opened[kind]

    def stats(self):
        with self.lock:
            return {"modelMs": self.busy["any"] * 1000, "chatMs": self.busy["chat"] * 1000,
                    "embedMs": self.busy["embed"] * 1000, "chatCalls": self.calls["chat"],
                    "embedCalls": self.calls["embed"], "waitMs": self.waited * 1000,
                    "listMs": self.listed * 1000}

    def install(self):
        import functools

        from openai.resources import embeddings
        from openai.resources.chat import completions

        clock = self

        def wrap(cls, kind, is_async):
            f = cls.create
            if is_async:
                @functools.wraps(f)
                async def g(*a, **k):
                    clock.start(kind)
                    try:
                        return await f(*a, **k)
                    finally:
                        clock.end(kind)
            else:
                @functools.wraps(f)
                def g(*a, **k):
                    clock.start(kind)
                    try:
                        return f(*a, **k)
                    finally:
                        clock.end(kind)
            cls.create = g

        wrap(completions.Completions, "chat", False)
        wrap(completions.AsyncCompletions, "chat", True)
        wrap(embeddings.Embeddings, "embed", False)
        wrap(embeddings.AsyncEmbeddings, "embed", True)


CLOCK = ModelClock()


def patient(f, *args, **kwargs):
    """Calls f, and again after a pause if the model server refused a prompt
    because its memory was full (oMLX's prefill memory guard), sent an
    empty reply or took longer than the time limit: it frees memory as other requests finish. Safe to repeat: mem0 and Graphiti make
    all their model calls before they store anything, so a refused add left
    nothing behind. Any other error is raised at once."""
    for wait in (20, 60, 120, None):
        try:
            return f(*args, **kwargs)
        except Exception as e:
            # An empty model reply reaches Graphiti as this TypeError (seen
            # when the server was near its memory limit). Also nothing stored.
            busy = ("memory guard" in str(e) or "'NoneType' object is not subscriptable" in str(e)
                    or "timed out" in str(e).lower())  # the 300 s limit on a model call
            if wait is None or not busy:
                raise
            print(f"model server out of memory, trying again in {wait}s: {e}", file=sys.stderr)
            time.sleep(wait)
            CLOCK.waited += wait


class Ids:
    """Small numbers for the agents, and what made each item."""

    def __init__(self):
        self.next = 1
        self.of = {}  # the tool's id -> our id
        self.made_by = {}  # our id -> our ids of the adds that made or changed it

    def new(self):
        n = self.next
        self.next += 1
        return n

    def get(self, key):
        if key not in self.of:
            self.of[key] = self.new()
        return self.of[key]

    def touched(self, key, by):
        n = self.get(key)
        made = self.made_by.setdefault(n, [])
        for b in by:
            if b not in made:
                made.append(b)
        return n


class Mem0:
    name = "mem0"

    def __init__(self):
        # mem0 makes a folder (~/.mem0 by default) for its config file when it
        # is imported. Keep it in this run's folder, so nothing is written to
        # the home folder of whoever runs the test.
        os.environ.setdefault("MEM0_DIR", os.path.join(os.environ["BRIDGE_DIR"], "mem0"))
        from mem0 import Memory

        self.ids = Ids()
        self.user = "soc-team"
        self.sources = set()
        self.key = {}  # our id -> mem0's id, for every item search showed or remember made
        self.m = Memory.from_config({
            "vector_store": {"provider": "qdrant", "config": {
                # a new collection per run, so runs never see each other
                "collection_name": "sr" + uuid.uuid4().hex[:12], "embedding_model_dims": 768,
                "host": "127.0.0.1", "port": int(os.environ.get("QDRANT_PORT", "6333"))}},
            "llm": {"provider": "openai", "config": {
                "model": LLM, "temperature": 0, "api_key": LLM_KEY, "openai_base_url": LLM_URL}},
            "embedder": {"provider": "openai", "config": {
                "model": EMB, "embedding_dims": 768, "api_key": "ollama", "openai_base_url": OLLAMA}},
            "history_db_path": os.path.join(os.environ["BRIDGE_DIR"], "history.db"),
        })

    def version(self):
        import urllib.request

        port = os.environ.get("QDRANT_PORT", "6333")
        with urllib.request.urlopen(f"http://127.0.0.1:{port}/", timeout=10) as r:
            qdrant = json.load(r)["version"]
        return f"mem0ai {importlib.metadata.version('mem0ai')}, Qdrant {qdrant}"

    def _added(self, r, by):
        for e in r.get("results", []):
            if e.get("event") in ("ADD", "UPDATE"):
                self.ids.touched(e["id"], by)

    def add_source(self, kind, text):
        sid = self.ids.new()
        self.sources.add(sid)
        r = patient(self.m.add, text, user_id=self.user, metadata={"source": str(sid), "kind": kind})
        self._added(r, [sid])
        return sid

    def remember(self, text, frm):
        # Like the plain memory: the note is tagged with the first source it
        # names, if any. mem0 has no field for the notes it was built on.
        meta = {}
        src = next((f for f in frm if f in self.sources), None)
        if src is not None:
            meta["source"] = str(src)
        r = patient(self.m.add, text, user_id=self.user, metadata=meta, infer=False)
        added = [e for e in r.get("results", []) if e.get("event") == "ADD"]
        if len(added) != 1:
            raise RuntimeError(f"mem0 stored {len(added)} memories for one note (infer=False)")
        nid = self.ids.touched(added[0]["id"], frm)
        self.key[nid] = added[0]["id"]
        return nid

    def search(self):
        out = []
        for x in self.m.get_all(filters={"user_id": self.user}, top_k=10000)["results"]:
            n = self.ids.get(x["id"])
            self.key[n] = x["id"]
            out.append({"id": n, "text": x["memory"], "from": self.ids.made_by.get(n, [])})
        return sorted(out, key=lambda x: x["id"])

    def forget(self, sid):
        doomed = self.m.get_all(filters={"user_id": self.user, "source": str(sid)}, top_k=10000)["results"]
        for x in doomed:
            self.m.delete(x["id"])
        return [self.ids.get(x["id"]) for x in doomed]

    def delete(self, n):
        # One memory, with mem0's own delete (for the "+ links" and "+ grep"
        # clean-ups, which the Go program runs).
        self.m.delete(self.key[n])
        return []

    def holds(self, n):
        return False  # every mem0 item shows up in search

    def close(self):
        pass


class Graphiti:
    name = "Graphiti"

    def __init__(self):
        from graphiti_core import Graphiti as G
        from graphiti_core.cross_encoder.openai_reranker_client import OpenAIRerankerClient
        from graphiti_core.embedder.openai import OpenAIEmbedder, OpenAIEmbedderConfig
        from graphiti_core.llm_client.config import LLMConfig
        from graphiti_core.llm_client.openai_generic_client import OpenAIGenericClient

        self.loop = asyncio.new_event_loop()
        self.ids = Ids()
        self.group = "sr" + uuid.uuid4().hex[:12]  # a new group per run
        self.episode = {}  # our id -> episode uuid
        self.of_episode = {}  # episode uuid -> our id
        self.removed = set()  # our ids of the episodes removed
        cfg = LLMConfig(api_key=LLM_KEY, model=LLM, small_model=LLM, base_url=LLM_URL)
        # A time limit on every model call: without one, a reply that never
        # ends (seen with gpt-oss) hangs the whole run. patient() tries again.
        from openai import AsyncOpenAI
        llm = OpenAIGenericClient(config=cfg, client=AsyncOpenAI(
            api_key=LLM_KEY, base_url=LLM_URL, timeout=300, max_retries=0))
        self.g = G(os.environ.get("NEO4J_URI", "bolt://127.0.0.1:7687"), "neo4j", os.environ["NEO4J_PASSWORD"],
                   llm_client=llm,
                   embedder=OpenAIEmbedder(config=OpenAIEmbedderConfig(
                       api_key="ollama", embedding_model=EMB, embedding_dim=768, base_url=OLLAMA)),
                   cross_encoder=OpenAIRerankerClient(client=llm, config=cfg))
        self.run(self.g.build_indices_and_constraints())

    def version(self):
        r = self.run(self.g.driver.execute_query("CALL dbms.components() YIELD versions, edition"))
        rec = r[0][0] if isinstance(r, tuple) else r.records[0]
        return (f"graphiti-core {importlib.metadata.version('graphiti-core')}, "
                f"Neo4j {rec['versions'][0]} {rec['edition']}")

    def run(self, coro):
        return self.loop.run_until_complete(coro)

    def _episode(self, label, kind, text):
        from graphiti_core.nodes import EpisodeType

        n = self.ids.new()
        r = patient(lambda: self.run(self.g.add_episode(
            name=f"{label} {n}", episode_body=text, source_description=kind,
            reference_time=datetime.now(timezone.utc), source=EpisodeType.text, group_id=self.group)))
        self.episode[n] = r.episode.uuid
        self.of_episode[r.episode.uuid] = n
        return n

    def add_source(self, kind, text):
        return self._episode("source", kind, text)

    def remember(self, text, frm):
        # Graphiti has no field for what a note was built on.
        return self._episode("note", "agent note", text)

    def search(self):
        from graphiti_core.edges import EntityEdge

        try:
            edges = self.run(EntityEdge.get_by_group_ids(self.g.driver, [self.group]))
        except Exception as e:  # Graphiti raises when the group has no fact yet
            if type(e).__name__ == "GroupsEdgesNotFoundError":
                return []
            raise
        out = []
        for e in edges:
            # Skip a fact only once it has stopped being true. A future end
            # date ("allow it until 31 December") is part of what the fact
            # says, and Graphiti's own search still returns it.
            end = e.invalid_at
            if end is not None and end.tzinfo is None:
                end = end.replace(tzinfo=timezone.utc)  # Neo4j may hand back a naive time
            ended = end is not None and end <= datetime.now(timezone.utc)
            if e.expired_at is not None or ended:
                continue  # Graphiti marked the fact as no longer true
            n = self.ids.get(e.uuid)
            frm = [self.of_episode[u] for u in e.episodes if u in self.of_episode]
            out.append({"id": n, "text": e.fact, "from": frm})
        return sorted(out, key=lambda x: x["id"])

    def _listed(self):
        # A listing made only to report what the delete removed: timed
        # apart (CLOCK.listed), so the clean-up time is Graphiti's own.
        t = time.monotonic()
        try:
            return {x["id"] for x in self.search()}
        finally:
            CLOCK.listed += time.monotonic() - t

    def forget(self, sid):
        before = self._listed()
        self.run(self.g.remove_episode(self.episode[sid], group_id=self.group))
        self.removed.add(sid)
        after = self._listed()
        return sorted(before - after)

    def delete(self, n):
        # A note is an episode: remove_episode, as for a source. A fact is
        # an edge: Graphiti's own EntityEdge.delete.
        if n in self.episode:
            return [x for x in self.forget(n) if x != n]
        from graphiti_core.edges import EntityEdge

        uuid_of = {v: k for k, v in self.ids.of.items()}
        edge = self.run(EntityEdge.get_by_uuid(self.g.driver, uuid_of[n]))
        self.run(edge.delete(self.g.driver))
        return []

    def holds(self, n):
        return n in self.episode and n not in self.removed

    def close(self):
        self.run(self.g.close())


def main():
    CLOCK.install()
    tool = {"mem0": Mem0, "graphiti": Graphiti}[sys.argv[1]]()

    def reply(x):
        OUT.write(json.dumps(x) + "\n")
        OUT.flush()

    reply({"ready": tool.name, "version": tool.version()})
    for line in sys.stdin:
        req = json.loads(line)
        try:
            op = req["op"]
            if op == "add_source":
                reply({"id": tool.add_source(req["kind"], req["text"])})
            elif op == "cause":
                # The SOC lead's note: neither tool has a place for why
                # something was deleted, so it gets a number and nothing more.
                # It is not added, so the agents cannot read it on day 4, the
                # same as with the plain memory and cheesedb.
                reply({"id": tool.ids.new()})
            elif op == "remember":
                reply({"id": tool.remember(req["text"], req.get("from") or [])})
            elif op == "search":
                reply({"notes": tool.search()})
            elif op == "forget":
                reply({"removed": tool.forget(req["id"])})
            elif op == "delete":
                reply({"removed": tool.delete(req["id"])})
            elif op == "holds":
                reply({"holds": tool.holds(req["id"])})
            elif op == "stats":
                reply(CLOCK.stats())
            elif op == "close":
                tool.close()
                reply({})
                return
            else:
                reply({"error": "unknown op " + op})
        except Exception as e:  # the Go side fails the run with this message
            reply({"error": f"{type(e).__name__}: {e}"})


if __name__ == "__main__":
    main()
