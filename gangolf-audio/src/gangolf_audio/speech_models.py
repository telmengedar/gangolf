"""The models that speak, and their files."""

from collections.abc import Callable, Iterable
from dataclasses import dataclass
from pathlib import Path

from gangolf_audio.models import ModelFile, ModelStore
from gangolf_audio.pokka_speech import PokkaSpeech

POKKA = ("bgub/pokka", "1d01f1defb43f71f35869675f0dd00be3a366ed1")
POKKA_FILES = (
    ("pokka-q8/config.json", 1_683, "183e9f4f1f28b9685738e921cbb7b7d7678fb9758fb85e503b3e94f42cc7807d"),
    ("pokka-q8/model.safetensors", 486_576_568, "6283fb01fecf1e36088b493928cdfebee317fa2e717dec37798f9823c4264e90"),
    ("pokka-q8/tokenizer-v5.json", 961_201, "631b948cc618319785a833f1d210b2d4c4278e7a2690cc0d559578e771036b46"),
    ("pokka-q8/voices/voices.json", 25_971, "615dabde306764eafbd84afba8a6a74f51e4f7ad661e0b83fb7453d7155beb7d"),
    ("pokka-q8/assets/en_us.json.gz", 1_347_651, "321b89f9cb51f374bee52c06d29a12af8bace6319266568d37c61185163f99b0"),
    ("pokka-q8/assets/en_gb.json.gz", 1_425_942, "d428710d59953a0025471750112ba8c60f2e9c355d6127cc3341d49097242a55"),
    ("pokka-q8/assets/en_pos.bin.gz", 1_217_674, "bc01b62dbef62ebc5620f0b43671598dd4b2543bba663fc7e4ff4c46a21f5327"),
)
POKKA_VOICES = {
    "de": ("pokka-q8/voices/presets/de.safetensors", 8_064, "ae3b7cd063d6e46017d70959df4f44ddc490850fa3519c76105e3f3490f08949"),
    "en-gb-f": ("pokka-q8/voices/presets/en-gb-f.safetensors", 8_608, "a751f195ef83bce4785d766a00def0a60134a8dc4699115de21ad01098ae3497"),
    "en-gb-m": ("pokka-q8/voices/presets/en-gb-m.safetensors", 8_608, "4c4d727291d330dc415f79d0b247a0d00ca6677477eb75eb9fc30677f5159f1f"),
    "en-gb-m2": ("pokka-q8/voices/presets/en-gb-m2.safetensors", 8_608, "151a3a720d9350896836b28ef1ecafd3e61956b8bc072d43d31fbe1b6c9925b1"),
    "en-gb-m3": ("pokka-q8/voices/presets/en-gb-m3.safetensors", 6_296, "bf5104d9a2a7984f06797330b73848f049da648324b34b21afc5704e338b7d2c"),
    "en-us-f": ("pokka-q8/voices/presets/en-us-f.safetensors", 8_608, "be449ded6dae9556589dde9accdc56328596982e68df619246ee73a526fd2989"),
    "en-us-f2": ("pokka-q8/voices/presets/en-us-f2.safetensors", 8_616, "b47676c4fb205cb32ae8b869f8787d30d54c2ded50cd62e2a0730eb6b257ab5a"),
    "en-us-m": ("pokka-q8/voices/presets/en-us-m.safetensors", 7_112, "c6087d75fbc9541d9a7697be533c83bc1f32cb2960104d879ecab9a6cdc207f5"),
    "en-us-m2": ("pokka-q8/voices/presets/en-us-m2.safetensors", 8_616, "602350dde103ab48ba053445220bbbf92c23f1a3854cf4f312ee56c93b738247"),
    "en-au-m": ("pokka-q8/voices/presets/en-au-m.safetensors", 8_608, "55945123010e36f855275dfdda94ac04ca15f609497daad2ef555a25b3fef396"),
    "en-intl-f": ("pokka-q8/voices/presets/en-intl-f.safetensors", 8_608, "46e70765937a0d45d8a5e59133f45fec5f53676e48c603828c97f83a7b5c13b8"),
    "en-intl-m": ("pokka-q8/voices/presets/en-intl-m.safetensors", 8_616, "2882f57827e82754390c290779cac03889acde3407a97132f44e582796eab0b5"),
}


@dataclass(frozen=True)
class SpeechModel:
    """The files of a model that speaks, one more for each of its voices, and how it is opened."""

    files: tuple[ModelFile, ...]
    voices: dict[str, ModelFile]
    open: Callable[[Path, dict[str, str]], PokkaSpeech]

    def load(self, store: ModelStore, voices: Iterable[str], pronunciations: dict[str, str]) -> PokkaSpeech:
        """Fetch what is missing of the model and of these voices, and open it."""
        paths = [store.fetch(file) for file in self.files]
        for voice in voices:
            store.fetch(self.voices[voice])
        return self.open(paths[0].parent, pronunciations)


SPEECH_MODELS = {
    "pokka": SpeechModel(
        tuple(ModelFile(*POKKA, *file) for file in POKKA_FILES),
        {voice: ModelFile(*POKKA, *file) for voice, file in POKKA_VOICES.items()},
        PokkaSpeech,
    ),
}
