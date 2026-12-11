"""Tests for the play subcommand (play_spec.rb equivalent)."""

import json
from pathlib import Path
from conftest import run_perfmonger, DATA_DIR


def test_play_outputs_json_records():
    """Should print 3 JSON records with correct keys for busy100.pgr."""
    result = run_perfmonger("play", str(DATA_DIR / "busy100.pgr"))
    assert result.returncode == 0

    lines = result.stdout.strip().splitlines()
    assert len(lines) == 3

    required_keys = {"time", "cpu", "disk", "net"}
    for line in lines:
        record = json.loads(line)
        assert required_keys.issubset(record.keys())


def test_play_plain_file_matches_fixture():
    """Should play plain pgr file and match expected output."""
    result = run_perfmonger("play", str(DATA_DIR / "busy100.pgr"))
    assert result.returncode == 0

    expected = (DATA_DIR / "busy100.pgr.played").read_text()
    assert result.stdout == expected


def test_play_gzipped_file_matches_fixture():
    """Should play gzipped pgr file and match expected output."""
    result = run_perfmonger("play", str(DATA_DIR / "busy100.pgr.gz"))
    assert result.returncode == 0

    expected = (DATA_DIR / "busy100.pgr.played").read_text()
    assert result.stdout == expected


def _assert_clean_failure(result):
    """Assert a non-zero exit without a Go panic trace on stderr."""
    assert result.returncode != 0
    assert "panic:" not in result.stderr
    assert "goroutine " not in result.stderr


def test_play_nonexistent_file_fails_cleanly(tmp_path):
    """Should exit non-zero without a panic for a nonexistent file."""
    result = run_perfmonger("play", str(tmp_path / "does-not-exist.pgr"))
    _assert_clean_failure(result)


def test_play_garbage_file_fails_cleanly(tmp_path):
    """Should exit non-zero without a panic for a non-gob file."""
    garbage = tmp_path / "garbage.pgr"
    garbage.write_text("this is not a gob stream\n" * 20)
    result = run_perfmonger("play", str(garbage))
    _assert_clean_failure(result)


def test_play_truncated_file_fails_cleanly(tmp_path):
    """Should exit non-zero without a panic for a truncated pgr file."""
    data = (DATA_DIR / "busy100.pgr").read_bytes()
    truncated = tmp_path / "truncated.pgr"
    truncated.write_bytes(data[: len(data) // 2])
    result = run_perfmonger("play", str(truncated))
    _assert_clean_failure(result)
