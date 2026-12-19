"""The native-isolation E2E script must fail when Claude settings gain a statusLine."""
import json
from pathlib import Path
import subprocess
import tempfile
import unittest


SCRIPT = Path(__file__).resolve().parent / "e2e" / "native_isolation.sh"
GATED = 'if [ "${CULLY_RUN_ACTIVE:-}" = "1" ]; then true; fi'


class NativeIsolationTest(unittest.TestCase):
    def run_script(self, settings):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            claude, codex, cursor = root / "claude", root / "codex", root / "cursor"
            skill = codex / ".cully-runtime" / "skills" / "cully"
            skill.mkdir(parents=True)
            (skill / "SKILL.md").write_text("x")
            claude.mkdir()
            (claude / "settings.json").write_text(json.dumps(settings))
            return subprocess.run(["bash", str(SCRIPT), str(claude), str(codex), str(cursor)],
                                  capture_output=True, text=True)

    def test_clean_settings_pass(self):
        hooks = {"hooks": {"Stop": [{"hooks": [{"command": GATED}]}]}}
        result = self.run_script(hooks)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_status_line_fails(self):
        settings = {"statusLine": {"type": "command", "command": "x"},
                    "hooks": {"Stop": [{"hooks": [{"command": GATED}]}]}}
        result = self.run_script(settings)
        self.assertNotEqual(result.returncode, 0, result.stdout)


if __name__ == "__main__":
    unittest.main()
