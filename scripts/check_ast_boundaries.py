#!/usr/bin/env python3
"""Architecture boundary gate over the tools/astgraph import graph.

Reads graph.json (built by tools/astgraph) and checks package-level rules:

  import-cycles  no import cycle between packages
  context-dag    packages of the six bounded contexts import only the
                 contexts they may depend on

Violations that exist today are recorded in a baseline file with a reason per
group. The gate fails on any violation the baseline does not list. It never
fails on a baseline entry that has gone away unless --strict is given; run
--update-baseline to shrink the file.

Python 3 standard library only. Exit codes: 0 clean, 1 new violations (or a
stale baseline with --strict), 2 bad input.
"""
import argparse
import json
import re
import sys
from collections import defaultdict
from pathlib import Path

DEFAULT_BASELINE = Path(__file__).resolve().parent / "testdata" / "ast_boundaries.baseline.json"
UNREVIEWED = "unreviewed"

# Bounded contexts of the target architecture. A package belongs to the
# context of its longest matching prefix; "*" matches one path segment.
# Packages that match nothing are not checked (reported by --unmapped).
# Paths that do not exist yet are fine: they only become active when created.
CONTEXTS = {
    "kernel": ["pkg/core/model", "pkg/core/value", "pkg/core/port"],
    "capabilities": ["pkg/chains", "x/*"],
    "ingestion": [
        "pkg/syncnet", "pkg/source", "pkg/window", "pkg/capture", "pkg/fetch",
        "pkg/execution", "execwire",
    ],
    "persistence": ["pkg/storage", "pkg/query"],
    "derived": [
        "pkg/feature", "pkg/declared", "pkg/projection", "pkg/anomaly",
        "internal/notifications",
    ],
    "delivery": [
        "pkg/api", "pkg/stream", "pkg/mcp", "pkg/ai", "pkg/app",
        "internal/config", "internal/opsguard", "cmd", "x/*/cmd", "x/*/bundle",
    ],
}

# The contexts each context may import (itself is always allowed).
ALLOWED = {
    "kernel": set(),
    "capabilities": {"kernel"},
    "ingestion": {"kernel", "capabilities"},
    "persistence": {"kernel", "capabilities"},
    "derived": {"kernel", "persistence"},
    "delivery": {"kernel", "capabilities", "ingestion", "persistence", "derived"},
}

# Test support packages: linked into tests only, never into a binary.
EXEMPT = [
    "e2e", "examples", "internal/testutil", "pkg/testchain", "pkg/app/apptest",
    "pkg/feature/featuretest", "pkg/stream/streamtest", "pkg/core/port/porttest",
    "internal/nativeobserve/observetest",
]

RULES = {
    "import-cycles": ("implemented", "no import cycle between packages"),
    "context-dag": ("implemented", "bounded contexts import only the contexts they may depend on"),
    "no-background-context": (
        "not implemented",
        "no context.Background() on the request path; planned with the request-context change",
    ),
    "no-sql-concatenation": (
        "not implemented",
        "no SQL string concatenation outside an allowlist; planned with the storage query work",
    ),
}


class InputError(Exception):
    """The graph or the baseline cannot be used."""


def _pattern(prefix):
    parts = (re.escape(p) if p != "*" else "[^/]+" for p in prefix.split("/"))
    return re.compile("^" + "/".join(parts) + "(/|$)")


_COMPILED = [
    (_pattern(prefix), context, len(prefix.replace("*", "")))
    for context, prefixes in CONTEXTS.items()
    for prefix in prefixes
]
_EXEMPT = [_pattern(p) for p in EXEMPT]


def context_of(pkg):
    """Return the context of a module-relative package path, or None."""
    if any(p.match(pkg) for p in _EXEMPT):
        return None
    best, best_len = None, -1
    for pattern, context, specificity in _COMPILED:
        if pattern.match(pkg) and specificity > best_len:
            best, best_len = context, specificity
    return best


def load_graph(path):
    """Return (module, sorted packages, set of import edges) with module-relative names."""
    try:
        with open(path, encoding="utf-8") as f:
            graph = json.load(f)
        module = graph["module"]
        nodes, edges = graph["nodes"], graph["edges"]
    except (OSError, ValueError, KeyError, TypeError) as err:
        raise InputError(f"cannot read graph {path}: {err}") from err

    def rel(pkg):
        if pkg == module:
            return "."
        return pkg[len(module) + 1:] if pkg.startswith(module + "/") else pkg

    try:
        packages = sorted({rel(n["id"]) for n in nodes if n["kind"] == "package"})
        imports = {
            (rel(e["from"]), rel(e["to"]))
            for e in edges
            if e["kind"] == "import" and e["from"] != e["to"]
        }
    except (KeyError, TypeError) as err:
        raise InputError(f"graph {path} has no node/edge kinds: {err}") from err
    if not packages:
        raise InputError(f"graph {path} has no packages")
    return module, packages, imports


def find_cycles(imports):
    """Return the import cycles as sorted package lists (strongly connected components)."""
    graph = defaultdict(set)
    for a, b in imports:
        graph[a].add(b)
        graph.setdefault(b, set())
    index, low, on_stack, stack, counter = {}, {}, set(), [], [0]
    cycles = []

    def visit(root):
        work = [(root, iter(sorted(graph[root])))]
        index[root] = low[root] = counter[0]
        counter[0] += 1
        stack.append(root)
        on_stack.add(root)
        while work:
            node, children = work[-1]
            for child in children:
                if child not in index:
                    index[child] = low[child] = counter[0]
                    counter[0] += 1
                    stack.append(child)
                    on_stack.add(child)
                    work.append((child, iter(sorted(graph[child]))))
                    break
                if child in on_stack:
                    low[node] = min(low[node], index[child])
            else:
                work.pop()
                if work:
                    parent = work[-1][0]
                    low[parent] = min(low[parent], low[node])
                if low[node] == index[node]:
                    component = []
                    while True:
                        member = stack.pop()
                        on_stack.discard(member)
                        component.append(member)
                        if member == node:
                            break
                    if len(component) > 1:
                        cycles.append(sorted(component))

    for node in sorted(graph):
        if node not in index:
            visit(node)
    return sorted(cycles)


def context_violations(imports):
    """Return {(from_context, to_context): sorted [(from_pkg, to_pkg)]} of forbidden imports."""
    found = defaultdict(list)
    for src, dst in sorted(imports):
        a, b = context_of(src), context_of(dst)
        if a is None or b is None or a == b or b in ALLOWED[a]:
            continue
        found[(a, b)].append((src, dst))
    return dict(found)


def load_baseline(path):
    """Return {"cycles": [[...]], "context-dag": {"a->b": {"reason": str, "edges": [[from, to]]}}}."""
    try:
        with open(path, encoding="utf-8") as f:
            data = json.load(f)
    except OSError as err:
        raise InputError(f"cannot read baseline {path}: {err}") from err
    except ValueError as err:
        raise InputError(f"baseline {path} is not JSON: {err}") from err
    try:
        cycles = [sorted(c) for c in data["import-cycles"]["allowed"]]
        groups = data["context-dag"]["allowed"]
        for key, group in groups.items():
            if key.split("->")[0] not in CONTEXTS or key.split("->")[1] not in CONTEXTS:
                raise InputError(f"baseline group {key!r} names an unknown context")
            reason = group["reason"].strip()
            if not reason or reason == UNREVIEWED:
                raise InputError(f"baseline group {key!r} needs a reason")
            group["edges"] = [tuple(e) for e in group["edges"]]
    except (KeyError, TypeError, AttributeError, IndexError) as err:
        raise InputError(f"baseline {path} is malformed: {err!r}") from err
    return {"cycles": cycles, "context-dag": groups}


def evaluate(imports, baseline):
    """Compare the graph with the baseline; return (new, stale) message lists."""
    new, stale = [], []
    allowed_cycles = {tuple(c) for c in baseline["cycles"]}
    cycles = {tuple(c) for c in find_cycles(imports)}
    for cycle in sorted(cycles - allowed_cycles):
        new.append("import-cycles: " + " <-> ".join(cycle))
    for cycle in sorted(allowed_cycles - cycles):
        stale.append("import-cycles: baseline cycle is gone: " + " <-> ".join(cycle))

    found = context_violations(imports)
    groups = baseline["context-dag"]
    for (a, b), edges in sorted(found.items()):
        known = set(groups.get(f"{a}->{b}", {}).get("edges", []))
        for src, dst in edges:
            if (src, dst) not in known:
                new.append(f"context-dag: {a} -> {b}: {src} imports {dst}")
    for key, group in sorted(groups.items()):
        a, b = key.split("->")
        current = set(found.get((a, b), []))
        for src, dst in group["edges"]:
            if (src, dst) not in current:
                stale.append(f"context-dag: {key}: {src} no longer imports {dst}")
    return new, stale


def write_baseline(path, imports, previous):
    """Rewrite the baseline from the current graph, keeping reasons of existing groups."""
    old = previous["context-dag"] if previous else {}
    groups = {}
    for (a, b), edges in sorted(context_violations(imports).items()):
        key = f"{a}->{b}"
        reason = old.get(key, {}).get("reason", UNREVIEWED)
        groups[key] = {"reason": reason, "edges": [list(e) for e in edges]}
    data = {
        "import-cycles": {"allowed": find_cycles(imports)},
        "context-dag": {"allowed": groups},
    }
    Path(path).parent.mkdir(parents=True, exist_ok=True)
    with open(path, "w", encoding="utf-8") as f:
        json.dump(data, f, indent=2, sort_keys=True)
        f.write("\n")
    return [k for k, g in groups.items() if g["reason"] == UNREVIEWED]


def print_rules():
    for name, (status, text) in RULES.items():
        print(f"{name:24} {status:16} {text}")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("--graph", help="graph.json written by tools/astgraph")
    parser.add_argument("--baseline", type=Path, default=DEFAULT_BASELINE)
    parser.add_argument("--list", action="store_true", help="list the rules and whether they are implemented")
    parser.add_argument("--unmapped", action="store_true", help="list packages that belong to no context")
    parser.add_argument("--strict", action="store_true", help="fail when the baseline lists violations that are gone")
    parser.add_argument("--update-baseline", action="store_true", help="rewrite the baseline from the graph")
    args = parser.parse_args(argv)

    if args.list:
        print_rules()
        return 0
    if not args.graph:
        parser.error("--graph is required")
    try:
        _, packages, imports = load_graph(args.graph)
        if args.unmapped:
            for pkg in packages:
                if context_of(pkg) is None:
                    print(pkg)
            return 0
        if args.update_baseline:
            try:
                previous = load_baseline(args.baseline)
            except InputError:
                previous = None
            unreviewed = write_baseline(args.baseline, imports, previous)
            for key in unreviewed:
                print(f"baseline group {key} needs a reason", file=sys.stderr)
            return 0
        baseline = load_baseline(args.baseline)
    except InputError as err:
        print(f"error: {err}", file=sys.stderr)
        return 2

    new, stale = evaluate(imports, baseline)
    for line in new:
        print(f"NEW  {line}")
    for line in stale:
        print(f"GONE {line}")
    checked = sum(1 for p in packages if context_of(p))
    print(f"{len(packages)} packages, {checked} in a context, {len(imports)} import edges: "
          f"{len(new)} new violations, {len(stale)} baseline entries gone")
    if new:
        print("fix the import, or record it in the baseline with a reason if it is accepted", file=sys.stderr)
        return 1
    if stale:
        print("run scripts/check_ast_boundaries.py --update-baseline to shrink the baseline", file=sys.stderr)
        if args.strict:
            return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
