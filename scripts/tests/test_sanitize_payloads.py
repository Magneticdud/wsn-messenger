"""Synthetic inputs only: never load local recordings in tests."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from sanitize_payloads import Sanitizer, convert, recording_files


class SanitizerTests(unittest.TestCase):
    def test_contacts_all_keeps_pushname_key(self):
        raw = [{"id": "390001112222@c.us", "name": "Synthetic Bob",
                "pushname": "Synthetic Bobby"}]

        clean = Sanitizer().clean(raw)
        serialized = json.dumps(clean)

        self.assertEqual(set(clean[0]), {"id", "name", "pushname"})
        self.assertTrue(clean[0]["pushname"].startswith("redacted-"))
        self.assertNotIn("Synthetic", serialized)
        self.assertNotIn("390001112222", serialized)

    def test_nested_personal_data_and_unknown_keys(self):
        raw = {
            "event": "message", "engine": "GOWS", "session": "Synthetic Shop",
            "me": {"id": "390001112222@c.us", "pushName": "Synthetic Alice"},
            "timestamp": 1790000000000,
            "payload": {
                "from": "390001112222@c.us", "to": "390003334444@c.us",
                "body": "Synthetic secret text", "hasMedia": True,
                "media": {"data": "c2VjcmV0", "base64": "c2VjcmV0",
                          "url": "https://private.invalid/secret?token=secret"},
                "_data": {"message": {"imageMessage": {
                    "jpegThumbnail": "c2VjcmV0", "caption": "Secret caption",
                    "contextInfo": {"mentionedJid": ["390003334444@c.us"]}}}},
                "contacts": [{"name": "Synthetic Bob", "phone": 390003334444}],
                "replyTo": {"body": "Synthetic quoted secret", "from": "390001112222@c.us"},
                "lastMessage": {"body": "Synthetic last secret", "ackName": "Synthetic ack"},
                "Synthetic Alice": {"latitude": 45.123, "longitude": 9.123},
                "bytes": [83, 69, 67, 82, 69, 84],
                "empty": "", "absent": None,
            },
        }
        clean = Sanitizer().clean(raw)
        serialized = json.dumps(clean)
        for secret in ("390001112222", "390003334444", "Synthetic", "secret",
                       "Secret caption", "c2VjcmV0", "private.invalid", "45.123", "9.123"):
            self.assertNotIn(secret, serialized)
        self.assertEqual(clean["event"], "message")
        self.assertEqual(clean["engine"], "GOWS")
        self.assertEqual(clean["me"]["id"], clean["payload"]["from"])
        self.assertEqual(clean["payload"]["to"], clean["payload"]["_data"]["message"]
                         ["imageMessage"]["contextInfo"]["mentionedJid"][0])
        self.assertTrue(clean["payload"]["hasMedia"])
        self.assertEqual(clean["timestamp"], 0)
        self.assertEqual(clean["payload"]["media"]["base64"], "Zml4dHVyZQ==")
        self.assertEqual(len(clean["payload"]["contacts"]), 1)
        self.assertEqual(clean["payload"]["replyTo"]["from"], clean["payload"]["from"])
        self.assertTrue(clean["payload"]["replyTo"]["body"].startswith("redacted-"))
        self.assertTrue(clean["payload"]["lastMessage"]["ackName"].startswith("redacted-"))

    def test_metadata_allowlist_and_determinism(self):
        a = {"event": "private event", "status": "private status", "body": "WORKING"}
        b = dict(reversed(list(a.items())))
        self.assertEqual(Sanitizer().clean(a), Sanitizer().clean(b))
        self.assertNotIn("WORKING", json.dumps(Sanitizer().clean(a)))
        self.assertEqual(Sanitizer().clean({"status": "WORKING"})["status"], "WORKING")

    def test_batch_is_repeatable_without_source_names_or_mutation(self):
        with tempfile.TemporaryDirectory() as root:
            root = Path(root)
            source = root / "raw"
            source.mkdir()
            day = source / "private-date"
            day.mkdir()
            raw = b'{"event":"message","payload":{"body":"Synthetic secret"}}'
            recording = day / "private-phone-id.json"
            recording.write_bytes(raw)
            first, second = root / "first", root / "second"
            self.assertEqual(convert(source, first), 1)
            self.assertEqual(convert(source, second), 1)
            self.assertEqual([p.name for p in first.iterdir()], ["fixture-0001.json"])
            self.assertEqual((first / "fixture-0001.json").read_bytes(),
                             (second / "fixture-0001.json").read_bytes())
            self.assertEqual(recording.read_bytes(), raw)
            self.assertEqual((first / "fixture-0001.json").stat().st_mode & 0o777, 0o600)
            with self.assertRaises(ValueError):
                convert(source, first)
            with self.assertRaises(ValueError):
                convert(source, source / "output")

    def test_invalid_batch_is_not_published_or_echoed(self):
        for invalid in ('{"body":"secret",', '{"number":NaN}', '["secret"]'):
            with self.subTest(invalid=invalid), tempfile.TemporaryDirectory() as root:
                root = Path(root)
                source, output = root / "raw", root / "fixtures"
                source.mkdir()
                (source / "a.json").write_text('{"body":"secret"}')
                (source / "b-secret.json").write_text(invalid)
                result = subprocess.run(
                    [sys.executable, str(Path(__file__).resolve().parents[1] /
                                         "sanitize_payloads.py"), str(source), str(output)],
                    capture_output=True, text=True,
                )
                self.assertEqual(result.returncode, 1)
                self.assertNotIn("secret", result.stdout + result.stderr)
                self.assertFalse(output.exists())
                self.assertEqual(list(root.glob(".wsn-fixtures-*")), [])

    def test_empty_and_symlink_inputs_are_rejected(self):
        with tempfile.TemporaryDirectory() as root:
            root = Path(root)
            source = root / "raw"
            source.mkdir()
            with self.assertRaises(ValueError):
                convert(source, root / "output")
            (source / "event.json").write_text('{"body":"secret"}')
            link = root / "link"
            link.symlink_to(source, target_is_directory=True)
            with self.assertRaises(ValueError):
                convert(link, root / "output")
            (source / "link.json").symlink_to(source / "event.json")
            with self.assertRaises(ValueError):
                convert(source, root / "output")

    def test_nested_symlink_directory_rejects_entire_batch(self):
        with tempfile.TemporaryDirectory() as root:
            root = Path(root)
            source, elsewhere = root / "raw", root / "elsewhere"
            source.mkdir()
            elsewhere.mkdir()
            (source / "event.json").write_text('{"body":"Synthetic regular text"}')
            (elsewhere / "event.json").write_text('{"body":"Synthetic linked text"}')
            nested = source / "nested"
            nested.mkdir()
            (nested / "linked").symlink_to(elsewhere, target_is_directory=True)
            output = root / "output"
            with self.assertRaises(ValueError):
                convert(source, output)
            self.assertFalse(output.exists())
            self.assertEqual(list(root.glob(".wsn-fixtures-*")), [])

    def test_scan_preserves_sorted_json_selection(self):
        with tempfile.TemporaryDirectory() as root:
            root = Path(root)
            nested = root / "nested"
            nested.mkdir()
            expected = [root / ".hidden.json", root / "a.json", nested / "z.json"]
            for path in reversed(expected):
                path.write_text('{"body":"Synthetic text"}')
            (root / "ignored.txt").write_text("not JSON")
            self.assertEqual(recording_files(root, True), sorted(expected))

    @unittest.skipUnless(os.name == "posix" and os.geteuid() != 0,
                         "requires Unix permissions without root bypass")
    def test_unreadable_directory_rejects_entire_batch(self):
        with tempfile.TemporaryDirectory() as root:
            root = Path(root)
            source = root / "raw"
            source.mkdir()
            (source / "event.json").write_text('{"body":"Synthetic accessible text"}')
            blocked = source / "blocked"
            blocked.mkdir()
            (blocked / "event.json").write_text('{"body":"Synthetic inaccessible text"}')
            output = root / "output"
            blocked.chmod(0)
            try:
                with self.assertRaises(PermissionError):
                    convert(source, output)
                self.assertFalse(output.exists())
                self.assertEqual(list(root.glob(".wsn-fixtures-*")), [])
                result = subprocess.run(
                    [sys.executable, str(Path(__file__).resolve().parents[1] /
                                         "sanitize_payloads.py"), str(source), str(output)],
                    capture_output=True, text=True,
                )
                self.assertEqual(result.returncode, 1)
                self.assertNotIn(str(root), result.stdout + result.stderr)
                self.assertFalse(output.exists())
            finally:
                blocked.chmod(0o700)


if __name__ == "__main__":
    unittest.main()
