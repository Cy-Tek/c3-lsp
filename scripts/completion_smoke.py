#!/usr/bin/env python3
"""Reusable JSON-RPC completion smoke test for c3-lsp.

The script opens a real document through LSP, optionally applies textual
replacements to the in-memory buffer, requests completion at a cursor marker,
and asserts required or forbidden completion labels. It is intentionally
stdlib-only so Codex can reuse it from any checkout without bootstrapping a
Python environment.
"""

from __future__ import annotations

import argparse
import json
import subprocess
import sys
import time
from dataclasses import dataclass, field
from pathlib import Path
from typing import Iterable, Sequence


DEFAULT_C3C_PATH = Path("/Users/cy-tek/libs/c3/c3c")
DEFAULT_STDLIB_PATH = Path("/Users/cy-tek/libs/c3/lib")
DEFAULT_MARKER = "|||"


@dataclass(frozen=True)
class Position:
    line: int
    character: int


@dataclass(frozen=True)
class Replacement:
    old: str
    new: str
    count: int = 1


@dataclass(frozen=True)
class ReplacementResult:
    text: str
    cursor_offset: int | None


@dataclass(frozen=True)
class SmokeConfig:
    server: list[str]
    root: Path
    doc: Path
    marker: str = DEFAULT_MARKER
    replacements: list[Replacement] = field(default_factory=list)
    require: list[str] = field(default_factory=list)
    forbid: list[str] = field(default_factory=list)
    trigger: str | None = None
    language_id: str = "c3"
    timeout: float = 15.0
    show: int = 40


@dataclass(frozen=True)
class SmokeResult:
    labels: list[str]
    position: Position
    item_count: int


def apply_replacements(text: str, replacements: Sequence[Replacement]) -> ReplacementResult:
    """Apply ordered string replacements and return the marker offset if any."""

    for replacement in replacements:
        occurrences = text.count(replacement.old)
        if occurrences < replacement.count:
            raise ValueError(
                f"replacement target found {occurrences} time(s), "
                f"need {replacement.count}: {replacement.old!r}"
            )
        text = text.replace(replacement.old, replacement.new, replacement.count)

    cursor_offset = text.find(DEFAULT_MARKER)
    if cursor_offset == -1:
        cursor_offset = None
    return ReplacementResult(text=text, cursor_offset=cursor_offset)


def position_for_offset(text: str, offset: int) -> Position:
    """Translate a byte-compatible Python string offset to an LSP position."""

    prefix = text[:offset]
    line = prefix.count("\n")
    line_start = prefix.rfind("\n") + 1
    return Position(line=line, character=len(prefix) - line_start)


def assert_labels(labels: Sequence[str], require: Sequence[str], forbid: Sequence[str]) -> None:
    """Raise AssertionError when required labels are absent or forbidden labels appear."""

    label_set = set(labels)
    missing = sorted(label for label in require if label not in label_set)
    forbidden = sorted(label for label in forbid if label in label_set)
    if missing or forbidden:
        raise AssertionError(
            "completion label assertion failed: "
            f"missing={missing}, forbidden={forbidden}, labels={list(labels)}"
        )


class JsonRpcClient:
    """Tiny stdio JSON-RPC client for one LSP process."""

    def __init__(self, command: Sequence[str], timeout: float):
        self.timeout = timeout
        self.proc = subprocess.Popen(
            list(command),
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )
        assert self.proc.stdout is not None

    def close(self) -> None:
        if self.proc.stdin is not None:
            self.proc.stdin.close()
        if self.proc.stdout is not None:
            self.proc.stdout.close()
        if self.proc.stderr is not None:
            self.proc.stderr.close()
        if self.proc.poll() is None:
            self.proc.terminate()
            try:
                self.proc.wait(timeout=1)
            except subprocess.TimeoutExpired:
                self.proc.kill()
                self.proc.wait()

    def send(self, payload: dict) -> None:
        assert self.proc.stdin is not None
        body = json.dumps(payload, separators=(",", ":")).encode()
        self.proc.stdin.write(b"Content-Length: " + str(len(body)).encode() + b"\r\n\r\n" + body)
        self.proc.stdin.flush()

    def read_message(self) -> dict:
        headers: dict[str, str] = {}
        line = b""
        deadline = time.time() + self.timeout
        assert self.proc.stdout is not None

        while time.time() < deadline:
            chunk = self._read_byte(deadline)
            line += chunk
            if line.endswith(b"\r\n"):
                text = line[:-2].decode()
                line = b""
                if text == "":
                    break
                key, value = text.split(":", 1)
                headers[key.lower()] = value.strip()
        else:
            raise TimeoutError("timed out reading JSON-RPC headers")

        length = int(headers["content-length"])
        body = self._read_exact(length, deadline)
        return json.loads(body)

    def wait_for_id(self, request_id: int) -> dict:
        while True:
            message = self.read_message()
            if message.get("id") == request_id:
                return message

    def _read_byte(self, deadline: float) -> bytes:
        assert self.proc.stdout is not None
        chunk = self.proc.stdout.read(1)
        if not chunk:
            stderr = self._stderr()
            raise RuntimeError(f"LSP server closed stdout\n{stderr}")
        return chunk

    def _read_exact(self, length: int, deadline: float) -> bytes:
        body = b""
        while len(body) < length:
            body += self._read_byte(deadline)
        return body

    def _stderr(self) -> str:
        if self.proc.stderr is None:
            return ""
        try:
            return self.proc.stderr.read().decode(errors="replace")
        except Exception:
            return ""


def completion_items(result: object) -> list[dict]:
    if isinstance(result, dict):
        items = result.get("items", [])
    else:
        items = result
    if not isinstance(items, list):
        raise TypeError(f"completion result is not a list: {result!r}")
    return [item for item in items if isinstance(item, dict)]


def run_completion_smoke(config: SmokeConfig) -> SmokeResult:
    """Run one completion request and assert the configured labels."""

    text = config.doc.read_text()
    replaced = apply_replacements(text, config.replacements)
    text = replaced.text
    marker_offset = text.find(config.marker)
    if marker_offset == -1:
        if replaced.cursor_offset is not None and config.marker == DEFAULT_MARKER:
            marker_offset = replaced.cursor_offset
        else:
            raise ValueError(f"cursor marker {config.marker!r} not found in opened document text")

    text_for_lsp = text[:marker_offset] + text[marker_offset + len(config.marker) :]
    position = position_for_offset(text, marker_offset)
    uri = "file://" + str(config.doc.resolve())

    client = JsonRpcClient(config.server, config.timeout)
    try:
        client.send(
            {
                "jsonrpc": "2.0",
                "id": 1,
                "method": "initialize",
                "params": {
                    "processId": None,
                    "rootUri": "file://" + str(config.root.resolve()),
                    "capabilities": {},
                    "clientInfo": {"name": "c3-lsp-completion-smoke"},
                },
            }
        )
        client.wait_for_id(1)
        client.send({"jsonrpc": "2.0", "method": "initialized", "params": {}})
        client.send(
            {
                "jsonrpc": "2.0",
                "method": "textDocument/didOpen",
                "params": {
                    "textDocument": {
                        "uri": uri,
                        "languageId": config.language_id,
                        "version": 1,
                        "text": text_for_lsp,
                    }
                },
            }
        )
        time.sleep(0.25)
        completion_params = {
            "textDocument": {"uri": uri},
            "position": {"line": position.line, "character": position.character},
            "context": {"triggerKind": 1},
        }
        if config.trigger:
            completion_params["context"] = {"triggerKind": 2, "triggerCharacter": config.trigger}
        client.send(
            {
                "jsonrpc": "2.0",
                "id": 2,
                "method": "textDocument/completion",
                "params": completion_params,
            }
        )
        response = client.wait_for_id(2)
    finally:
        client.close()

    if "error" in response:
        raise RuntimeError(json.dumps(response["error"], indent=2))

    items = completion_items(response.get("result"))
    labels = [item.get("label", "") for item in items]
    assert_labels(labels, config.require, config.forbid)
    return SmokeResult(labels=labels, position=position, item_count=len(items))


def parse_replacement(value: str) -> Replacement:
    old, separator, new = value.partition("=")
    if separator == "":
        raise argparse.ArgumentTypeError("--replace must be OLD=NEW")
    return Replacement(old=old, new=new)


def default_server_command(repo_root: Path, include_default_args: bool) -> list[str]:
    command = [str(repo_root / "server/bin/c3lsp")]
    if include_default_args:
        command.extend(["-c3c-path", str(DEFAULT_C3C_PATH), "-stdlib-path", str(DEFAULT_STDLIB_PATH)])
    return command


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path, default=Path.cwd(), help="LSP workspace root")
    parser.add_argument("--doc", type=Path, required=True, help="Document to open")
    parser.add_argument("--server", nargs="+", help="Server command. Defaults to server/bin/c3lsp plus local C3 args.")
    parser.add_argument("--no-default-c3-args", action="store_true", help="Do not add default local c3c/stdlib args")
    parser.add_argument("--replace", action="append", type=parse_replacement, default=[], help="Apply OLD=NEW before opening")
    parser.add_argument("--marker", default=DEFAULT_MARKER, help="Cursor marker in final opened text")
    parser.add_argument("--require", action="append", default=[], help="Completion label that must be present")
    parser.add_argument("--forbid", action="append", default=[], help="Completion label that must be absent")
    parser.add_argument("--trigger", help="Completion trigger character to send in LSP context")
    parser.add_argument("--language-id", default="c3", help="LSP language id")
    parser.add_argument("--timeout", type=float, default=15.0, help="JSON-RPC read timeout in seconds")
    parser.add_argument("--show", type=int, default=40, help="Number of labels to print")
    return parser


def smoke_config_from_args(args: argparse.Namespace) -> SmokeConfig:
    repo_root = Path(__file__).resolve().parents[1]
    server = args.server or default_server_command(repo_root, not args.no_default_c3_args)
    return SmokeConfig(
        server=list(server),
        root=args.root,
        doc=args.doc,
        marker=args.marker,
        replacements=list(args.replace),
        require=list(args.require),
        forbid=list(args.forbid),
        trigger=args.trigger,
        language_id=args.language_id,
        timeout=args.timeout,
        show=args.show,
    )


def print_result(result: SmokeResult, show: int) -> None:
    print(
        json.dumps(
            {
                "item_count": result.item_count,
                "position": {"line": result.position.line, "character": result.position.character},
                "labels": result.labels[:show],
            },
            indent=2,
        )
    )


def main(argv: Iterable[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(list(argv) if argv is not None else None)
    config = smoke_config_from_args(args)
    try:
        result = run_completion_smoke(config)
    except Exception as exc:
        print(f"completion smoke failed: {exc}", file=sys.stderr)
        return 1
    print_result(result, config.show)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
