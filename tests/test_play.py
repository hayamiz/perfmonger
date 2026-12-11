"""Tests for the play subcommand (play_spec.rb equivalent)."""

import json

import pytest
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


def test_play_invalid_disk_only_regex_fails_cleanly():
    """Should exit non-zero and print usage for an invalid --disk-only regex."""
    result = run_perfmonger(
        "play", "--disk-only", "(", str(DATA_DIR / "busy100.pgr")
    )
    _assert_clean_failure(result)
    assert "Error: invalid --disk-only regex" in result.stderr
    assert "Usage:" in result.stderr
    assert result.stdout == ""


def _disk_devices(stdout):
    return [json.loads(line)["disk"]["devices"] for line in stdout.splitlines()]


def test_play_disk_only_keeps_matching_device():
    """Should keep only the device that matches --disk-only."""
    result = run_perfmonger(
        "play", "--disk-only", "^sda1$", str(DATA_DIR / "busy100.pgr")
    )
    assert result.returncode == 0
    devices = _disk_devices(result.stdout)
    assert len(devices) == 3
    assert all(d == ["sda1"] for d in devices)


def test_play_disk_only_without_match_shows_no_devices():
    """Should show no sda* devices when --disk-only matches nothing."""
    result = run_perfmonger(
        "play", "--disk-only", "nomatch_zzz", str(DATA_DIR / "busy100.pgr")
    )
    assert result.returncode == 0
    devices = _disk_devices(result.stdout)
    assert len(devices) == 3
    assert all(d == [] for d in devices)
    assert "sda" not in result.stdout


def _assert_clean_runtime_error(result):
    """Assert a clean `Error:` line: no panic and no cobra usage text."""
    assert result.returncode != 0
    assert "Error:" in result.stderr
    assert "panic:" not in result.stderr
    assert "goroutine " not in result.stderr
    assert "Usage:" not in result.stderr


@pytest.mark.parametrize("content", [b"", b"\x00"], ids=["empty", "one-byte"])
def test_play_short_file_fails_cleanly(tmp_path, content):
    """Should report a clean error for a 0-byte or 1-byte log file."""
    short = tmp_path / "short.pgr"
    short.write_bytes(content)
    result = run_perfmonger("play", str(short))
    _assert_clean_runtime_error(result)


def test_play_runtime_error_omits_usage(tmp_path):
    """Should not print usage text for a runtime error such as a bad log."""
    garbage = tmp_path / "garbage.pgr"
    garbage.write_text("this is not a gob stream\n" * 20)
    result = run_perfmonger("play", str(garbage))
    _assert_clean_runtime_error(result)


def test_play_flag_error_prints_usage():
    """Should still print usage for an unknown flag."""
    result = run_perfmonger("play", "--bogus")
    assert result.returncode != 0
    assert "Usage:" in result.stderr
