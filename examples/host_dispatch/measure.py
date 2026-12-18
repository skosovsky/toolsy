"""Replay fixed, synthetic conversations from TestCatalogExperiment offline."""
import json
import sys
from collections import Counter
from pathlib import Path
from time import perf_counter_ns

import tiktoken

SEARCH = {"name": "tool_search", "description": "Find matching reports",
          "inputSchema": {"type": "object", "properties": {"query": {"type": "string"}},
                          "required": ["query"]}}


def encode(value):
    return json.dumps(value, ensure_ascii=False, separators=(",", ":")).encode()


def replay(row, mode, tools):
    sample = row["Samples"][mode]
    picked = sample["Selection"]
    targets = row["targets"] or []
    names = picked["Names"] or []
    hits = picked["Hits"] or []
    assert names == [hit["name"] for hit in hits]
    assert not row["pins"] and set(names) <= set(row["show"])
    assert set(targets) <= set(row["show"]) == set(tools)
    top = set(names[:5])
    missing = not set(targets) <= set(names)
    stats = Counter(rows=1, answerable=int(bool(targets)), actions=len(targets),
                    covered=len(top.intersection(targets)),
                    complete=int(bool(targets) and set(targets) <= top),
                    miss=int(missing), empty=int(not targets),
                    false=int(not targets and bool(names) and mode != "full"),
                    limited=int(picked["Limited"]), selection_ns=sample["Nanos"])
    history = [{"user": row["query"]}]
    transcript = []
    start = perf_counter_ns()

    def turn(schemas, reply, result=None):
        wire = encode({"history": history, "tools": schemas})
        if len(wire) > row["bytes"] or len(schemas) > row["count"]:
            stats["overflow"] = 1
            return False
        if len(transcript) == 5:
            stats["step_limit"] = 1
            return False
        stats["schema"] += len(encode(schemas))
        transcript.append((wire, encode(reply)))
        history.append({"assistant": reply})
        if result is not None:
            history.append({"tool": result})
        return True

    def simulate():
        schemas = [tools[name] for name in names]
        if mode != "full":
            if not turn([SEARCH], {"call": "tool_search", "query": row["query"]}, hits):
                return False
            if missing:
                if not turn(schemas, {"request": "full"}):
                    return False
                schemas = list(tools.values())
        for name in targets:
            field = tools[name]["inputSchema"]["required"][0]
            value = "2026-12-18" if field == "date" else "fixture"
            if not turn(schemas, {"call": name, "args": {field: value}}, {"ok": True}):
                return False
        return turn(schemas, {"answer": "done" if targets else "unavailable"})

    stats["finished"] = int(simulate())
    stats["replay_ns"] = perf_counter_ns() - start
    stats["steps"] = len(transcript)
    return stats, transcript


def measure(rows, mode, tools, tokenizer):
    totals = Counter()
    longest = 0
    cache = {}
    transcripts = []
    for row in rows:
        stats, conversation = replay(row, mode, tools)
        longest = max(longest, stats["steps"])
        for request, response in conversation:
            stats["bytes"] += len(request) + len(response)
            # Meter the cold run without a discount, even for duplicate inputs.
            cache[request] = len(tokenizer.encode_ordinary(request.decode()))
            out = len(tokenizer.encode_ordinary(response.decode()))
            stats["tokens"] += cache[request] + out
            stats["output"] += out
        totals.update(stats)
        transcripts.append((row, conversation))
    for row, first in transcripts:
        _, repeated = replay(row, mode, tools)
        assert repeated == first
        for request, _ in repeated:
            totals["cached"] += cache[request]
    assert totals["tokens"] - totals["cached"] == totals["output"]
    totals["max_steps"] = longest
    return dict(totals)


def main(path):
    if tiktoken.__version__ != "0.14.0":
        raise SystemExit("Use tiktoken==0.14.0")
    tokenizer = tiktoken.get_encoding("o200k_base")
    for dataset in json.loads(Path(path).read_bytes()):
        tools = {schema["name"]: schema for schema in dataset["Tools"]}
        rows = [r for r in dataset["Rows"] if r["split"] == "eval"]
        for mode in ("full", "tags", "local"):
            print(json.dumps(dict(size=len(tools), mode=mode,
                                  **measure(rows, mode, tools, tokenizer))))


if __name__ == "__main__":
    main(sys.argv[1])
