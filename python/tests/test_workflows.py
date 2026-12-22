"""Every CI job says how long it may take: without timeout-minutes a hung download or guest
holds its runner for GitHub's six hours, past the night's merge window."""

import re
from pathlib import Path

import pytest

WORKFLOWS = sorted((Path(__file__).resolve().parents[2] / ".github/workflows").glob("*.yml"))


def jobs(text: str) -> dict[str, str]:
    """Each job's text by its name; the files are plain enough to split by indentation."""
    parts = re.split(r"^  ([a-z0-9-]+):$", text.split("\njobs:\n", 1)[1], flags=re.M)
    return dict(zip(parts[1::2], parts[2::2], strict=True))


@pytest.mark.parametrize("workflow", WORKFLOWS, ids=lambda p: p.name)
def test_every_job_has_a_timeout(workflow):
    found = jobs(workflow.read_text())
    assert found
    missing = [
        n for n, body in found.items() if not re.search(r"^    timeout-minutes: \d+$", body, re.M)
    ]
    assert missing == []
