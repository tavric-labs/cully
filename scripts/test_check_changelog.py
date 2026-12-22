import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location("check_changelog", Path(__file__).with_name("check-changelog.py"))
checker = importlib.util.module_from_spec(spec)
spec.loader.exec_module(checker)


class ReleasePromotionTest(unittest.TestCase):
    before = "# Changelog\n\n## Unreleased\n\n- First fix.\n- Second fix.\n\n## 1.2.0\n\n- Shipped.\n"
    after = before.replace("## Unreleased\n", "## Unreleased\n\n## 1.3.0\n")

    def test_complete_promotion(self):
        self.assertTrue(checker.release_promotion(self.before, self.after))

    def test_extra_release_notes_are_allowed(self):
        after = self.after.replace("- Second fix.", "- Second fix.\n- Release maintenance.")
        self.assertTrue(checker.release_promotion(self.before, after))

    def test_dropped_or_rewritten_pending_note_fails(self):
        for replacement in ("", "- Rewritten fix."):
            with self.subTest(replacement=replacement):
                self.assertFalse(checker.release_promotion(self.before, self.after.replace("- First fix.", replacement)))

    def test_reordered_pending_notes_fail(self):
        after = self.after.replace("- First fix.\n- Second fix.", "- Second fix.\n- First fix.")
        self.assertFalse(checker.release_promotion(self.before, after))

    def test_existing_history_cannot_change(self):
        self.assertFalse(checker.release_promotion(self.before, self.after.replace("- Shipped.", "- Changed.")))

    def test_version_must_be_newer(self):
        for version in ("1.2.0", "1.1.0", "next"):
            with self.subTest(version=version):
                self.assertFalse(checker.release_promotion(self.before, self.after.replace("1.3.0", version)))

    def test_unreleased_must_be_empty(self):
        after = self.after.replace("## Unreleased\n", "## Unreleased\n\n- Still pending.\n")
        self.assertFalse(checker.release_promotion(self.before, after))

    def test_empty_or_removed_unreleased_is_not_a_promotion(self):
        self.assertFalse(checker.release_promotion(self.after, self.after))
        self.assertFalse(checker.release_promotion(self.before, self.after.replace("## Unreleased", "# Pending")))


if __name__ == "__main__":
    unittest.main()
