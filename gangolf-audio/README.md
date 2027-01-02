# Gangolf Audio

Hold a key, speak, release: the text appears in the terminal. The speech is transcribed on this laptop and is not sent anywhere yet.

It runs on Linux with an X11 session, which is the usual session of Linux Mint.

## Install once

```
sudo apt install curl libportaudio2
curl -LsSf https://astral.sh/uv/install.sh | sh
```

Open a new terminal afterwards, so that it finds `uv`.

## Start

From the checkout of the repository:

```
uv run --project gangolf-audio gangolf-audio
```

The first start downloads Python packages and the speech model (1.7 GB). Later starts use the files on disk.

It works when these two lines appear, with your graphics card and your numbers:

```
Model qwen3-asr-1.7b on NVIDIA GeForce RTX 4050 Laptop GPU, free video memory 5.5 GB before loading, 3.2 GB after
Ready. Hold F8 for Selene, F9 for Gangolf. Ctrl+C ends.
```

If the first line says `on the CPU`, the tool still works, only slower. The text in brackets says what to check:

| Text | Check |
|---|---|
| `the Vulkan library libvulkan.so.1 is missing` | `sudo apt install libvulkan1`, then start the tool again |
| `Vulkan shows no separate GPU` | Run `nvidia-smi`. If it does not list the RTX 4050, install the NVIDIA driver with the Driver Manager of Linux Mint and restart. If it does, check that `prime-select query` does not say `intel` |
| `loading on … failed` | The card was found, but the model did not start on it. Often too little video memory is free: close other programs or choose `whisper-large-v3-turbo` |

Then hold F8, speak and release:

```
REC → Selene
transcribing → Selene
Selene: Can you open the second task? (en, 0.6 s)
```

The seconds are the time the transcription took.

## Settings

The file is `~/.config/gangolf-audio/config.toml`. The first start writes it. A change takes effect at the next start.

| Setting | Default | Meaning |
|---|---|---|
| `model` | `qwen3-asr-1.7b` | or `whisper-large-v3-turbo` (0.9 GB, the smallest file), `cohere-transcribe-2.0` (1.4 GB, does not use `names`) |
| `language` | `auto` | or `en`, `de`, if the language is recognised wrongly |
| `names` | Gangolf, Selene, DiVoid, OBS | names the model should know. An empty list `[]` switches this off |
| `microphone` | empty: the system default | a part of the device name. Read the note on OBS below first |
| `keep_recordings` | `false` | `true` stores every recording as a WAV file in `~/.local/share/gangolf-audio/recordings`. Nothing there is deleted automatically |
| `targets` | Selene F8, Gangolf F9 | name and key of each target |

**F8 and F9 are debugger keys in many editors.** While the tool runs, it takes its keys away from every other program. If you need them in the editor, set other keys under `targets`, for example `key = "Pause"`. While you hold one of the keys, no other program receives any typing.

On some laptops F8 and F9 control media or brightness unless Fn is held. If nothing happens, hold Fn too, or set other keys.

**Leave `microphone` empty if OBS uses the same microphone.** A device name usually opens the hardware directly, and then only one program can use it: either the tool stops with `the microphone does not open`, or OBS gets no sound from it. To use a certain microphone in both, choose it as the input device in the sound settings of Linux Mint and keep the setting empty.

## Compare the models

1. Set `keep_recordings = true` and start the tool.
2. Make about ten recordings: names, mostly English, some German, one silent.
3. End the tool with Ctrl+C and run each model over the folder:

```
uv run --project gangolf-audio gangolf-audio transcribe ~/.local/share/gangolf-audio/recordings --model qwen3-asr-1.7b
uv run --project gangolf-audio gangolf-audio transcribe ~/.local/share/gangolf-audio/recordings --model whisper-large-v3-turbo
uv run --project gangolf-audio gangolf-audio transcribe ~/.local/share/gangolf-audio/recordings --model cohere-transcribe-2.0
```

Each run writes a table `transcripts-<model>.csv` into the folder. Put the best model into the settings.

## First check on the laptop

These points could not be checked without the laptop:

1. Put another window in front, for example the editor. Hold F8, speak, release. The terminal shows Selene and the text, and the editor does not react to F8. Do the same with F9 and Gangolf.
2. The `Model` line names the RTX 4050 and the video memory. Let OBS record beside it and look for dropped frames in its statistics.
3. Compare the models as described above.

## Tests

```
uv run --directory gangolf-audio pytest
```
