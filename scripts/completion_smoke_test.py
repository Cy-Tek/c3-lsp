import subprocess
import tempfile
import unittest
from pathlib import Path

import completion_smoke


class CompletionSmokeTests(unittest.TestCase):
    def test_apply_replacements_preserves_cursor_marker(self):
        text = "fn void main()\n{\n\tvalue.old();\n}\n"

        result = completion_smoke.apply_replacements(
            text,
            [completion_smoke.Replacement("value.old();", "value.new|||")],
        )

        self.assertEqual(result.text, "fn void main()\n{\n\tvalue.new|||\n}\n")
        self.assertEqual(result.cursor_offset, result.text.index("|||"))

    def test_assert_labels_reports_missing_and_forbidden(self):
        with self.assertRaisesRegex(AssertionError, "missing.*internal.*forbidden.*inner_pool"):
            completion_smoke.assert_labels(
                labels=["inner_pool"],
                require=["internal"],
                forbid=["inner_pool"],
            )

    def test_marker_completion_can_run_against_fake_lsp(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            doc = root / "sample.c3"
            fake_server = root / "fake_lsp.py"
            doc.write_text("module app;\nfn void main(){ receiver.i||| }\n")
            fake_server.write_text(
                """#!/usr/bin/env python3
import json
import sys

def send(payload):
    body = json.dumps(payload, separators=(",", ":")).encode()
    sys.stdout.buffer.write(b"Content-Length: " + str(len(body)).encode() + b"\\r\\n\\r\\n" + body)
    sys.stdout.buffer.flush()

while True:
    line = sys.stdin.buffer.readline()
    if not line:
        break
    if not line.lower().startswith(b"content-length:"):
        continue
    length = int(line.split(b":", 1)[1].strip())
    sys.stdin.buffer.readline()
    payload = json.loads(sys.stdin.buffer.read(length))
    method = payload.get("method")
    if method == "initialize":
        send({"jsonrpc": "2.0", "id": payload["id"], "result": {"capabilities": {}}})
    elif method == "textDocument/completion":
        send({
            "jsonrpc": "2.0",
            "id": payload["id"],
            "result": [
                {"label": "internal"},
                {"label": "SystemDescriptor.initialized"},
            ],
        })
"""
            )
            fake_server.chmod(0o755)

            result = completion_smoke.run_completion_smoke(
                completion_smoke.SmokeConfig(
                    server=[str(fake_server)],
                    root=root,
                    doc=doc,
                    require=["internal", "SystemDescriptor.initialized"],
                    forbid=["inner_pool"],
                )
            )

            self.assertEqual(result.labels, ["internal", "SystemDescriptor.initialized"])
            self.assertEqual(result.position.line, 1)


if __name__ == "__main__":
    unittest.main()
