from pathlib import Path

import pytest

from gangolf_audio.api_keys import ApiKeys
from gangolf_audio.errors import ToolError


def test_store_when_the_file_is_missing_creates_it_for_the_user_only(tmp_path: Path) -> None:
    path = tmp_path / "gangolf-audio" / "api-keys.json"

    ApiKeys(path).store("Selene", "ID.SECRET")

    assert ApiKeys(path).read("Selene") == "ID.SECRET"
    assert path.stat().st_mode & 0o777 == 0o600
    assert list(path.parent.iterdir()) == [path]


def test_store_when_other_targets_have_keys_keeps_them(tmp_path: Path) -> None:
    api_keys = ApiKeys(tmp_path / "api-keys.json")
    api_keys.store("Selene", "OLD")
    api_keys.store("Gangolf", "OTHER")

    api_keys.store("Selene", "NEW")

    assert (api_keys.read("Selene"), api_keys.read("Gangolf")) == ("NEW", "OTHER")


@pytest.mark.parametrize("text", ["", "SECRET\nmore", "Bearer SECRET", "SECRETé"])
def test_store_when_the_text_is_no_key_refuses_it_without_repeating_it(text: str, tmp_path: Path) -> None:
    with pytest.raises(ToolError) as refused:
        ApiKeys(tmp_path / "api-keys.json").store("Selene", text)

    assert str(refused.value) == "this is not an API key, nothing was stored"
    assert list(tmp_path.iterdir()) == []


def test_read_when_nothing_is_stored_returns_none(tmp_path: Path) -> None:
    assert ApiKeys(tmp_path / "api-keys.json").read("Selene") is None


@pytest.mark.parametrize(
    "content", ['{"Selene": "SECRET', '["SECRET"]', '{"Selene": "SECRET\\nmore"}', '{"Selene": ["SECRET"]}', ""]
)
def test_read_when_the_file_is_damaged_says_so_without_its_content(content: str, tmp_path: Path) -> None:
    path = tmp_path / "api-keys.json"
    path.write_text(content)

    with pytest.raises(ToolError) as refused:
        ApiKeys(path).read("Selene")

    assert str(refused.value) == f"{path} is damaged, delete it and store the API keys again"


def test_store_when_an_earlier_login_was_killed_replaces_its_open_file(tmp_path: Path) -> None:
    path = tmp_path / "api-keys.json"
    partial = tmp_path / "api-keys.json.part"
    partial.write_text("half")
    partial.chmod(0o644)

    ApiKeys(path).store("Selene", "ID.SECRET")

    assert ApiKeys(path).read("Selene") == "ID.SECRET"
    assert path.stat().st_mode & 0o777 == 0o600
    assert list(tmp_path.iterdir()) == [path]
