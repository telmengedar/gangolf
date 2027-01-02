"""The speech recognition models, and the download of model files."""

import hashlib
import http.client
import os
import urllib.request
from collections.abc import Callable
from dataclasses import dataclass
from pathlib import Path

from gangolf_audio.errors import ToolError

HUGGING_FACE = "https://huggingface.co"
CHUNK_BYTES = 1 << 20
TIMEOUT_SECONDS = 30
PROGRESS_STEPS = 10


@dataclass(frozen=True)
class ModelFile:
    """One file at a fixed revision of a model repository."""

    repository: str
    revision: str
    name: str
    size: int
    sha256: str
    takes_names: bool = False


MODELS = {
    "qwen3-asr-1.7b": ModelFile(
        "handy-computer/Qwen3-ASR-1.7B-gguf",
        "0e0a596e3959c3f3f2ab7d443a5b6f0f4a4bba6f",
        "Qwen3-ASR-1.7B-Q6_K.gguf",
        1_692_554_208,
        "c75a961b7134a6c952d89797865cb0d0376876185aee04ef6d12c31c2952e4e1",
        takes_names=True,
    ),
    "whisper-large-v3-turbo": ModelFile(
        "handy-computer/whisper-large-v3-turbo-gguf",
        "18ada752005f5fddef499256f9a458d0b37a203a",
        "whisper-large-v3-turbo-Q8_0.gguf",
        886_381_728,
        "257aa7ec9121c22c167d5e2c49e3e76b4ba0e6e27ebc13074eba0a80f8190220",
        takes_names=True,
    ),
    "cohere-transcribe-2.0": ModelFile(
        "handy-computer/cohere-transcribe-2.0-gguf",
        "c5ee570b152bafdede71a08da15a10526d889209",
        "cohere-transcribe-2.0-Q4_K_M.gguf",
        1_404_711_296,
        "27ce7f9d9a69bf00353e8d69a17a4a79f070fad993a3e836ab76514589da8890",
    ),
}

SPEECH_CHECK = ModelFile(
    "handy-computer/silero-vad-v6.2-gguf",
    "a9b2d61c20ae4ddf3644edb34969e8185a485448",
    "silero-vad-v6.2-F32.gguf",
    1_241_056,
    "0d871a800c420fdd5d1b17a3aea4296d1c39608f0ff4a9295eb76457eb1c88e6",
)


class ModelStore:
    """The folder of verified model files."""

    def __init__(self, folder: Path, address: str, progress: Callable[[str, int, int], None]) -> None:
        self._folder = folder
        self._address = address
        self._progress = progress

    def fetch(self, file: ModelFile) -> Path:
        """Return the local path of a file, downloading and verifying it first if it is missing."""
        path = self._folder / file.name
        if path.exists():
            return path

        partial = path.with_name(f"{path.name}.part")
        try:
            path.parent.mkdir(parents=True, exist_ok=True)
            digest = self._download(file, partial)
        except (OSError, http.client.HTTPException) as error:
            partial.unlink(missing_ok=True)
            raise ToolError(f"download of {file.name} failed: {error}") from error
        if digest != file.sha256:
            partial.unlink()
            raise ToolError(f"download of {file.name} is damaged or was changed (wrong SHA-256), it was deleted")
        os.replace(partial, path)
        return path

    def _download(self, file: ModelFile, partial: Path) -> str:
        url = f"{self._address}/{file.repository}/resolve/{file.revision}/{file.name}"
        digest = hashlib.sha256()
        received = 0
        with urllib.request.urlopen(url, timeout=TIMEOUT_SECONDS) as response, partial.open("wb") as output:
            while chunk := response.read(CHUNK_BYTES):
                output.write(chunk)
                digest.update(chunk)
                received += len(chunk)
                if received * PROGRESS_STEPS // file.size > (received - len(chunk)) * PROGRESS_STEPS // file.size:
                    self._progress(file.name, received, file.size)
        return digest.hexdigest()
