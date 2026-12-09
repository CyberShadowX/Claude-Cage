import unittest
from pathlib import Path

source = Path(__file__).with_name("native-ime.py").read_text()
header, separator, _ = source.partition("import gi")
if not separator:
    raise RuntimeError("native-ime.py no longer has an import boundary for the probe predicate")
namespace = {"__name__": "native_ime_under_test"}
exec(header, namespace)
needs_focus_probe = namespace["needs_focus_probe"]
next_main_source = namespace["next_main_source"]
REQUEST_PRIORITY = namespace["REQUEST_PRIORITY"]
PROBE_WAIT_PRIORITY = namespace["PROBE_WAIT_PRIORITY"]


class FocusProbeTests(unittest.TestCase):
    def test_text_commit_does_not_wait_for_the_caret_probe(self):
        for mode in ("commit", "update", "cancel"):
            self.assertFalse(needs_focus_probe(mode, True))
            self.assertFalse(needs_focus_probe(mode, False, purpose=8, phone=True))

    def test_begin_reuses_a_field_that_already_answered(self):
        self.assertFalse(needs_focus_probe("begin", True))
        self.assertTrue(needs_focus_probe("begin", False))

    def test_status_still_probes_and_passwords_do_not(self):
        self.assertTrue(needs_focus_probe("status", True))
        self.assertFalse(needs_focus_probe("status", True, purpose=8))
        self.assertFalse(needs_focus_probe("status", False, purpose=9))

    def test_phone_text_still_probes(self):
        self.assertTrue(needs_focus_probe("phone-text", True, phone=True))
        self.assertTrue(needs_focus_probe("phone-char", False, purpose=8, phone=True))
        self.assertFalse(needs_focus_probe("phone-text", True, phone=False))

    def test_commit_runs_before_a_waiting_caret_probe(self):
        # idle_add is 200 and timeout_add is 0. That order lets the probe timer
        # run before a commit queued at idle, which is the pre-fix schedule.
        old_request, old_probe = 200, 0
        waiting = [
            {"name": "probe", "priority": old_probe, "ready": True, "seq": 0},
            {"name": "commit", "priority": old_request, "ready": True, "seq": 1},
        ]
        self.assertEqual(next_main_source(waiting)["name"], "probe")
        waiting[0]["priority"] = PROBE_WAIT_PRIORITY
        waiting[1]["priority"] = REQUEST_PRIORITY
        self.assertLess(REQUEST_PRIORITY, PROBE_WAIT_PRIORITY)
        self.assertEqual(next_main_source(waiting)["name"], "commit")
        body = source.split("import gi", 1)[1]
        self.assertIn("GLib.timeout_add_full(REQUEST_PRIORITY, 0, probe)", body)
        self.assertIn("GLib.timeout_add_full(PROBE_WAIT_PRIORITY, 15, finish)", body)


if __name__ == "__main__":
    unittest.main()
