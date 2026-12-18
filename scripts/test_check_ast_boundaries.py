"""Tests for check_ast_boundaries.py on small fixture graphs; no Go toolchain needed."""
import contextlib
import importlib.util
import io
import json
from pathlib import Path
import tempfile
import unittest

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("check_ast_boundaries", HERE / "check_ast_boundaries.py")
gate = importlib.util.module_from_spec(spec)
spec.loader.exec_module(gate)

MODULE = "example.test/m"


def graph(imports, extra_packages=()):
    """Build an astgraph-shaped document from (from, to) module-relative imports."""
    packages = {p for edge in imports for p in edge} | set(extra_packages)
    return {
        "module": MODULE,
        "nodes": [{"id": f"{MODULE}/{p}", "kind": "package"} for p in sorted(packages)]
        + [{"id": f"{MODULE}/{p}.F", "kind": "func"} for p in sorted(packages)],
        "edges": [{"from": f"{MODULE}/{a}", "to": f"{MODULE}/{b}", "kind": "import", "n": 1} for a, b in imports]
        + [{"from": f"{MODULE}/{a}.F", "to": f"{MODULE}/{b}.F", "kind": "call", "n": 1} for a, b in imports],
    }


def empty_baseline(unmapped=()):
    return {
        "import-cycles": {"allowed": []},
        "context-dag": {"allowed": {}},
        "unmapped": {"count": len(unmapped), "packages": sorted(unmapped)},
    }


class Fixture:
    def __init__(self, test, imports, baseline=None, unmapped=()):
        self.dir = Path(tempfile.mkdtemp())
        test.addCleanup(lambda: __import__("shutil").rmtree(self.dir, ignore_errors=True))
        self.graph = self.dir / "graph.json"
        self.graph.write_text(json.dumps(graph(imports)))
        self.baseline = self.dir / "baseline.json"
        if baseline is None:
            baseline = empty_baseline(unmapped)
        elif "unmapped" not in baseline:
            baseline = {**baseline, "unmapped": {"count": len(unmapped), "packages": sorted(unmapped)}}
        self.baseline.write_text(json.dumps(baseline))

    def run(self, *args):
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            code = gate.main(["--graph", str(self.graph), "--baseline", str(self.baseline), *args])
        return code, out.getvalue(), err.getvalue()


class ContextMapping(unittest.TestCase):
    def test_longest_prefix_wins_and_star_matches_one_segment(self):
        cases = {
            "pkg/core/port": "kernel",
            "pkg/core/port/sub": "kernel",
            "pkg/core/gethconv": None,
            "pkg/chains/evm": "capabilities",
            "x/arc/collector": "capabilities",
            "x/arc/cmd/indexer-arc": "delivery",
            "x/stablenet/bundle": "delivery",
            "pkg/storage/postgres": "persistence",
            "pkg/storagex": None,
            "cmd/indexer": "delivery",
            "execwire/spool": "ingestion",
            "pkg/testchain": None,
            "pkg/core/port/porttest": None,
            "internal/config": "delivery",
            "internal/unknown": None,
        }
        for pkg, want in cases.items():
            with self.subTest(pkg=pkg):
                self.assertEqual(gate.context_of(pkg), want)

    def test_every_context_has_an_allowed_set(self):
        self.assertEqual(set(gate.CONTEXTS), set(gate.ALLOWED))
        for allowed in gate.ALLOWED.values():
            self.assertLessEqual(allowed, set(gate.CONTEXTS))


class Cycles(unittest.TestCase):
    def test_cycle_found(self):
        self.assertEqual(
            gate.find_cycles({("a", "b"), ("b", "c"), ("c", "a"), ("c", "d")}),
            [["a", "b", "c"]],
        )

    def test_acyclic_and_diamond_are_clean(self):
        self.assertEqual(gate.find_cycles({("a", "b"), ("a", "c"), ("b", "d"), ("c", "d")}), [])

    def test_two_separate_cycles(self):
        self.assertEqual(gate.find_cycles({("a", "b"), ("b", "a"), ("x", "y"), ("y", "x")}), [["a", "b"], ["x", "y"]])


class Gate(unittest.TestCase):
    def test_clean_graph_passes(self):
        fx = Fixture(self, [("pkg/fetch", "pkg/core/port"), ("pkg/app", "pkg/fetch"), ("x/arc", "pkg/chains")])
        code, out, _ = fx.run()
        self.assertEqual(code, 0, out)
        self.assertIn("0 new violations", out)

    def test_context_violation_fails(self):
        fx = Fixture(self, [("pkg/core/port", "pkg/fetch")])
        code, out, err = fx.run()
        self.assertEqual(code, 1)
        self.assertIn("NEW  context-dag: kernel -> ingestion: pkg/core/port imports pkg/fetch", out)
        self.assertIn("baseline", err)

    def test_new_lines_come_before_the_hint_and_the_hint_names_the_graph(self):
        fx = Fixture(self, [("pkg/core/port", "pkg/fetch")])
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            gate.main(["--graph", str(fx.graph), "--baseline", str(fx.baseline)])
        self.assertTrue(out.getvalue().startswith("NEW "))
        self.assertTrue(out.getvalue().rstrip().endswith("baseline entries gone"))
        fx2 = Fixture(self, [("pkg/app", "pkg/fetch")], {
            "import-cycles": {"allowed": []},
            "context-dag": {"allowed": {"kernel->ingestion": {"reason": "k", "edges": [["pkg/core/port", "pkg/fetch"]]}}},
        })
        code, _, err = fx2.run()
        self.assertEqual(code, 0)
        self.assertIn(f"--graph {fx2.graph} --update-baseline", err)

    def test_chain_importing_another_context_fails(self):
        fx = Fixture(self, [("x/arc/collector", "pkg/window")])
        self.assertEqual(fx.run()[0], 1)

    def test_import_cycle_fails(self):
        fx = Fixture(self, [("internal/a", "internal/b"), ("internal/b", "internal/a")])
        code, out, _ = fx.run()
        self.assertEqual(code, 1)
        self.assertIn("NEW  import-cycles: internal/a <-> internal/b", out)

    def test_baseline_allows_listed_violation_only(self):
        baseline = {
            "import-cycles": {"allowed": []},
            "context-dag": {"allowed": {"kernel->ingestion": {
                "reason": "known",
                "edges": [["pkg/core/port", "pkg/fetch"]],
            }}},
        }
        fx = Fixture(self, [("pkg/core/port", "pkg/fetch")], baseline)
        self.assertEqual(fx.run()[0], 0)
        # A second violation between the same contexts is new.
        fx = Fixture(self, [("pkg/core/port", "pkg/fetch"), ("pkg/core/model", "pkg/window")], baseline)
        code, out, _ = fx.run()
        self.assertEqual(code, 1)
        self.assertIn("pkg/core/model imports pkg/window", out)
        self.assertNotIn("pkg/core/port imports pkg/fetch", out)

    def test_stale_baseline_entry_fails_only_when_strict(self):
        baseline = {
            "import-cycles": {"allowed": []},
            "context-dag": {"allowed": {"kernel->ingestion": {"reason": "known", "edges": [["pkg/core/port", "pkg/fetch"]]}}},
        }
        fx = Fixture(self, [("pkg/app", "pkg/fetch")], baseline)
        code, out, _ = fx.run()
        self.assertEqual(code, 0)
        self.assertIn("GONE context-dag: kernel->ingestion", out)
        self.assertEqual(fx.run("--strict")[0], 1)

    def test_test_support_packages_are_exempt(self):
        fx = Fixture(self, [("pkg/testchain", "pkg/app"), ("pkg/core/port/porttest", "pkg/fetch")])
        self.assertEqual(fx.run()[0], 0)

    def test_unmapped_lists_packages_outside_contexts(self):
        fx = Fixture(self, [("pkg/app", "internal/unknown")])
        code, out, _ = fx.run("--unmapped")
        self.assertEqual((code, out.split()), (0, ["internal/unknown"]))


class Inputs(unittest.TestCase):
    def test_bad_graph_and_baseline_exit_two(self):
        fx = Fixture(self, [("a", "b")])
        fx.graph.write_text("{not json")
        self.assertEqual(fx.run()[0], 2)
        fx.graph.write_text(json.dumps({"module": MODULE, "nodes": [], "edges": []}))
        self.assertEqual(fx.run()[0], 2)
        fx = Fixture(self, [("a", "b")])
        fx.baseline.write_text("[]")
        self.assertEqual(fx.run()[0], 2)
        fx.baseline.unlink()
        self.assertEqual(fx.run()[0], 2)

    def test_baseline_group_needs_a_reason(self):
        for reason in ("", "  ", gate.UNREVIEWED):
            with self.subTest(reason=reason):
                baseline = {
                    "import-cycles": {"allowed": []},
                    "context-dag": {"allowed": {"kernel->ingestion": {"reason": reason, "edges": []}}},
                }
                self.assertEqual(Fixture(self, [("a", "b")], baseline).run()[0], 2)

    def test_unknown_context_in_baseline_exit_two(self):
        baseline = {"import-cycles": {"allowed": []}, "context-dag": {"allowed": {"kernel->nowhere": {"reason": "x", "edges": []}}}}
        self.assertEqual(Fixture(self, [("a", "b")], baseline).run()[0], 2)

    def test_malformed_group_keys_exit_two_without_a_traceback(self):
        for key in ("a->b->c", "kernel", "kernel->", "->kernel", "kernel->nowhere"):
            with self.subTest(key=key):
                baseline = {"import-cycles": {"allowed": []}, "context-dag": {"allowed": {key: {"reason": "x", "edges": []}}}}
                code, _, err = Fixture(self, [("a", "b")], baseline).run()
                self.assertEqual(code, 2)
                self.assertIn("error:", err)

    def test_missing_graph_argument_is_a_usage_error(self):
        with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit) as raised:
            gate.main([])
        self.assertEqual(raised.exception.code, 2)


class Rules(unittest.TestCase):
    def test_list_marks_unimplemented_rules(self):
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            self.assertEqual(gate.main(["--list"]), 0)
        lines = {line.split()[0]: line for line in out.getvalue().splitlines()}
        self.assertIn(" implemented ", lines["import-cycles"])
        self.assertIn(" implemented ", lines["context-dag"])
        self.assertIn("not implemented", lines["no-background-context"])
        self.assertIn("not implemented", lines["no-sql-concatenation"])


class UpdateBaseline(unittest.TestCase):
    def test_update_keeps_reasons_and_takes_new_ones_from_the_command_line(self):
        baseline = {
            "import-cycles": {"allowed": []},
            "context-dag": {"allowed": {"kernel->ingestion": {"reason": "keep me", "edges": [["pkg/core/port", "pkg/fetch"]]}}},
        }
        fx = Fixture(self, [("pkg/core/port", "pkg/fetch"), ("pkg/fetch", "pkg/api")], baseline)
        code, _, err = fx.run("--update-baseline", "--reason", "ingestion->delivery=accepted for now")
        self.assertEqual((code, err), (0, ""))
        data = json.loads(fx.baseline.read_text())
        groups = data["context-dag"]["allowed"]
        self.assertEqual(groups["kernel->ingestion"]["reason"], "keep me")
        self.assertEqual(groups["ingestion->delivery"]["reason"], "accepted for now")
        self.assertEqual(fx.run()[0], 0)

    def test_update_refuses_groups_without_a_reason_and_writes_nothing(self):
        for reasons in ([], ["ingestion->delivery="], [f"ingestion->delivery={gate.UNREVIEWED}"]):
            with self.subTest(reasons=reasons):
                fx = Fixture(self, [("pkg/fetch", "pkg/api")])
                before = fx.baseline.read_text()
                args = ["--update-baseline"]
                for r in reasons:
                    args += ["--reason", r]
                code, _, err = fx.run(*args)
                self.assertEqual(code, 2)
                self.assertIn("ingestion->delivery needs a reason", err)
                self.assertEqual(fx.baseline.read_text(), before)


class KernelAndUnmapped(unittest.TestCase):
    def test_kernel_importing_an_unmapped_package_is_a_violation(self):
        fx = Fixture(self, [("pkg/core/port", "internal/userop")], unmapped=["internal/userop"])
        code, out, _ = fx.run()
        self.assertEqual(code, 1)
        self.assertIn("NEW  context-dag: kernel -> unmapped: pkg/core/port imports internal/userop", out)

    def test_kernel_unmapped_import_can_be_baselined(self):
        baseline = {
            "import-cycles": {"allowed": []},
            "context-dag": {"allowed": {"kernel->unmapped": {
                "reason": "known",
                "edges": [["pkg/core/port", "internal/userop"]],
            }}},
        }
        fx = Fixture(self, [("pkg/core/port", "internal/userop")], baseline, unmapped=["internal/userop"])
        self.assertEqual(fx.run()[0], 0)

    def test_kernel_importing_test_support_or_itself_is_fine(self):
        fx = Fixture(self, [("pkg/core/port", "pkg/core/model"), ("pkg/core/port", "pkg/testchain")], unmapped=[])
        self.assertEqual(fx.run()[0], 0)

    def test_other_contexts_may_import_unmapped_packages(self):
        fx = Fixture(self, [("pkg/app", "internal/userop")], unmapped=["internal/userop"])
        self.assertEqual(fx.run()[0], 0)

    def test_new_unmapped_package_fails_and_is_named(self):
        fx = Fixture(self, [("pkg/app", "internal/userop"), ("pkg/app", "internal/fresh")], unmapped=["internal/userop"])
        code, out, _ = fx.run()
        self.assertEqual(code, 1)
        self.assertIn("NEW  unmapped:", out)
        self.assertIn("internal/fresh", out)
        self.assertNotIn("internal/userop,", out)

    def test_unmapped_package_that_gets_mapped_is_only_a_note(self):
        fx = Fixture(self, [("pkg/app", "pkg/fetch")], unmapped=["pkg/fetch"])
        code, out, _ = fx.run()
        self.assertEqual(code, 0)
        self.assertIn("GONE unmapped: pkg/fetch", out)
        self.assertEqual(fx.run("--strict")[0], 1)

    def test_unmapped_count_must_match_its_list(self):
        fx = Fixture(self, [("pkg/app", "internal/userop")])
        data = json.loads(fx.baseline.read_text())
        data["unmapped"] = {"count": 5, "packages": ["internal/userop"]}
        fx.baseline.write_text(json.dumps(data))
        self.assertEqual(fx.run()[0], 2)

    def test_baseline_without_unmapped_section_is_input_error(self):
        fx = Fixture(self, [("pkg/app", "pkg/fetch")])
        data = json.loads(fx.baseline.read_text())
        del data["unmapped"]
        fx.baseline.write_text(json.dumps(data))
        self.assertEqual(fx.run()[0], 2)


class RepositoryBaseline(unittest.TestCase):
    def test_committed_baseline_loads_and_every_group_has_a_reason(self):
        baseline = gate.load_baseline(gate.DEFAULT_BASELINE)
        self.assertEqual(baseline["cycles"], [])
        for key, group in baseline["context-dag"].items():
            self.assertTrue(group["reason"].strip(), key)
            self.assertEqual(group["edges"], sorted(group["edges"]), f"{key} edges are not sorted")
        self.assertIn("kernel->unmapped", baseline["context-dag"])
        self.assertEqual(baseline["unmapped"], sorted(baseline["unmapped"]))


if __name__ == "__main__":
    unittest.main()
