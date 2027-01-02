# Gangolf Audio

Hold a key, speak, release: the text appears in the terminal and is sent to the target of the key. F8 is Selene, F9 is Gangolf. The speech is transcribed on this laptop, only the text leaves it.

It runs on Linux with an X11 session and the sound system PipeWire, which is what Linux Mint 22 uses.

## Install once

```
sudo apt install curl
curl -LsSf https://astral.sh/uv/install.sh | sh
```

Open a new terminal afterwards, so that it finds `uv`.

## Store the two API keys once

Make both keys first, while you are not streaming: each is visible once when it is made.

**Selene.** The key belongs to your own DiVoid user, so that Selene sees who speaks.

1. Open `https://divoid.mamgo.io/api-keys` and choose `Create key`. The page needs administrator rights.
2. User: you. Rights: only `message`, which reaches the messages of this user and nothing else. A server that does not offer it yet: only `write`. Ends: `Never`. Create the key and copy it.

**Gangolf.** The key belongs to user 42 of the Gangolf API. A key of a newly made user does not work, it may not write to the channel `localhost/host`. The first line asks for an administrator key of the Gangolf API without showing it. The new key is the value of `token` in the answer, without the quotation marks.

```
read -rsp "Administrator key: " ADMIN; echo
curl -sS http://gangolf:8092/api/v3/users/42/tokens -H @<(printf 'Authorization: Bearer %s' "$ADMIN") -H 'Content-Type: application/json' -d '{"name":"Gangolf Audio","scope":"api","permissions":["host"]}'
unset ADMIN
```

**Store both.** This asks for the two keys, one after the other. **Paste nothing before the first question is on screen:** until then the program is not running yet, and a pasted key is shown. From the first question until the command ends nothing you paste appears. Wait for each question: what you paste earlier is thrown away.

```
uv run --project gangolf-audio gangolf-audio setup
```

It works when both lines end with `the server accepts it`:

```
API key for Selene stored, the server accepts it
API key for Gangolf stored, the server accepts it
```

The check sends no message. For Selene it lists one message of the user of the key, so it cannot show whether the key may send: a key with only `read` passes it too. For Gangolf it reads the account of the key and cannot show whether the key may write to `localhost/host`. In both cases the first spoken line shows that.

| Text | Meaning |
|---|---|
| `REFUSED` | The key does not work. It was not stored, an earlier key stays |
| `NOT CHECKED` | The key was stored, but the server was not reached or did not answer as expected. Check the address in the settings and the network |
| `unchanged` | You pressed Enter without a key |

To replace one key, also while the tool runs, name its target:

```
uv run --project gangolf-audio gangolf-audio login Selene
```

The keys are in `~/.config/gangolf-audio/api-keys.json`, which only your user can read. The tool never shows them.

## Choose the microphone once

```
uv run --project gangolf-audio gangolf-audio microphone
```

It lists the microphones by name and asks for a number. The names are an example:

```
1  Built-in Audio Analog Stereo
2  SC450USB Mono
3  Voice Effects (effect or virtual, no microphone)
Number of the microphone (Enter alone changes nothing): 2
Microphone stored: SC450USB Mono. The next start uses it
```

The effect chain is in the list too, marked as an effect. Effects such as a compressor or a noise gate are made for listeners. In a first comparison `qwen3-asr-1.7b` and `whisper-large-v3-turbo` understood more words without them: with these two models, choose the raw microphone here and use the effect chain only for OBS. `cohere-transcribe-2.0` understood about as many words with them, so it can use either. OBS, the effect chain and this tool can use the microphone at the same time, started in any order.

## Start

From the checkout of the repository:

```
uv run --project gangolf-audio gangolf-audio
```

The first start downloads Python packages and the speech model (1.4 GB). Later starts use the files on disk.

Each start then runs the model over silence of several lengths, so that the graphics card translates its programs before you speak and not during a line. This can take a few minutes the first time, and a line such as `Prepared 3 of 7` shows each length that is done. On the graphics card, each recording is filled up with silence to one of these lengths: 5, 10, 20, 30, 60, 90 or 120 seconds.

It works when these lines appear, with your graphics card, your numbers and your microphone:

```
Model cohere-transcribe-2.0 on NVIDIA GeForce RTX 4050 Laptop GPU, free video memory 6.0 GB before loading, 4.5 GB after
Microphone: SC450USB Mono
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
Selene: Can you open the second task? (language not reported, 0.5 s)
Selene: sent
```

The seconds are the time the transcription took. `cohere-transcribe-2.0` does not report the language, the two other models do. If there was no speech, nothing is sent.

## Two voices for the stream

**Selene and Gangolf speak with AI voices.** They are computed by a speech model; no person is speaking. The sources and licences are named below the settings of the voices.

The tool can speak, with one voice for Selene and one for Gangolf. The voices are computed on two CPUs of this laptop, not on the graphics card. For now it speaks what you give the command `say`; the answers are not read out by themselves yet.

**Choose the output once:**

```
uv run --project gangolf-audio gangolf-audio outputs
```

It lists all outputs and asks for one. The voices are played there and nowhere else, so choose what OBS records: if that is a virtual channel of yours that you also route to your headphones, choose this channel, and you hear the voices through it. The names are an example:

```
1  Built-in Audio Analog Stereo
2  SC450USB Analog Stereo
3  Desktop Audio (effect or virtual, no device)
Number of the output for the voices (Enter alone changes nothing): 3
The voices are played on: Desktop Audio (effect or virtual, no device)
```

If no output is chosen, or the chosen one is not there, nothing is played. The tool never takes another output instead. It creates no outputs and changes nothing in PipeWire or OBS.

**Hear them.** The first time this downloads the speech model (490 MB). Without a text it speaks an English and a German sample:

```
uv run --project gangolf-audio gangolf-audio say Selene
uv run --project gangolf-audio gangolf-audio say Gangolf "Good evening, and welcome to the stream."
```

The model is loaded first, then each text gives a line with its own time. The times are yours:

```
Speech model pokka ready after 1.5 s
Selene: speaking, first sound after 0.8 s
```

The time to the first sound does not contain the loading of the model.

**Keep the voices out of your microphone.** Choose the microphone by name with the command `microphone`: the tool then records that source and no other. With the system default, the tool refuses to start if that default is an output. It cannot notice if the default becomes an output while it runs, if the chosen source is an effect chain that mixes the voices in, or if loudspeakers play them into the room. Use headphones.

Not everything is read out. A text that looks like it holds a key or token is not spoken at all. A sentence with a web address, IP address, e-mail address or file path is left out, as are code blocks and tables. Any name with a dot counts as a web address, so a file name such as `config.toml` leaves its sentence out too; `Node.js` and `ASP.NET` are read. A server name without a dot, a port or a scheme, such as `gangolf/keys`, is not recognised. A long text is cut after at most 600 characters. A password made of normal words, or a street address in a sentence, is not recognised.

| Text | Meaning |
|---|---|
| `NOT SPOKEN (looks like a key)` | Nothing of the text is read |
| `NOT SPOKEN (nothing left to say)` | Only things that are not read were in it |
| `NOT SPOKEN (no voice is set for this name in …)` | See `voices` under settings |
| `no output is chosen for the voices` | Run the command `outputs` |
| `the output … is not there` | Plug it in, or run `outputs` again |
| `the sound could not be played on …` | The output went away while the voice was playing |

The speech model is [Pokka](https://github.com/bgub/pokka) by bgub (Apache-2.0). It contains the Mimi codec by Kyutai (CC-BY-4.0). The voices `en-gb-f` and `en-us-m2` come from the CSTR VCTK Corpus by Christophe Veaux, Junichi Yamagishi and Kirsten MacDonald, University of Edinburgh (speakers p229 and p363, enhanced copies from `kyutai/tts-voices`, CC-BY-4.0), the German voice `de` from Thorsten-Voice by Thorsten Müller (`TV-24kHz-Neutral`, CC-BY-4.0; his original releases are CC0). These licences ask for a credit: name them where your stream names its sources. Another voice has its own source, see the model's [voice list](https://huggingface.co/bgub/pokka).

## When lines take long

End the tool and run this once. It takes about five minutes or more, needs no microphone and sends nothing:

```
uv run --project gangolf-audio gangolf-audio measure
```

It writes `~/.local/share/gangolf-audio/measurement.txt`. The file holds waiting times for silence, the versions of engine and driver, and the name and free memory of the graphics card. Each time is written at once, so the file is useful even if a part says `ENDED EARLY` or you stop with Ctrl+C. It has no speech, no names from the settings and no API keys.

## When a line is not sent

| Text | Meaning |
|---|---|
| `NOT SENT (no API key)` | Store the key with `setup`, as described above |
| `NOT SENT (server not reached)` | Check the network. Gangolf is reachable in the home network only |
| `NOT SENT (HTTP 401)` or `(HTTP 403)` | The key is wrong, was ended, or may not do this. Make a new one |
| `UNCLEAR, it may have arrived` | The server may have the line, but did not confirm it. Look at the target before you send it again |

The tool never repeats a line by itself. Such lines stay in `~/.local/share/gangolf-audio/unsent`, one file for each, and the start shows how many there are. This sends all of them once more, also the unclear ones:

```
uv run --project gangolf-audio gangolf-audio resend
```

To drop a line instead, delete its file.

## Settings

The file is `~/.config/gangolf-audio/config.toml`. The first start writes it. A change takes effect at the next start. A file written by an earlier version keeps its model: to use the new default, set `model = "cohere-transcribe-2.0"` in it.

| Setting | Default | Meaning |
|---|---|---|
| `model` | `cohere-transcribe-2.0` | it had the fewest word errors in a first comparison, with one German speaker. Or `whisper-large-v3-turbo` (0.9 GB, the smallest file), `qwen3-asr-1.7b` (1.7 GB) |
| `language` | `auto` | or `en`, `de`, if the language is recognised wrongly |
| `names` | Gangolf, Selene, DiVoid, OBS | names the model should know. An empty list `[]` switches this off, and `corrections` too |
| `corrections` | nine spellings | misheard names and the right ones, see below |
| `microphone` | empty: the system default | the name of the microphone. Set it with the command `microphone`, as described above. Empty or `pipewire` records the default input of the system, also if that is an effect chain. The line `Microphone:` at the start names it |
| `keep_recordings` | `false` | `true` stores every recording as a WAV file in `~/.local/share/gangolf-audio/recordings`. Nothing there is deleted automatically |
| `voices` | Selene `en-gb-f`, Gangolf `en-us-m2` in English and `de` in German, all `pokka` | the speech model and voice of each target in each language, see below. A language without an entry is not spoken |
| `pronunciations` | DiVoid, Pull Request, Retry, mergen | terms said as English words, see below |
| `play_on` | empty: nothing is spoken | the output the voices are played on. Set it with the command `outputs` |
| `targets` | Selene F8, Gangolf F9 | the targets, see below |

Each target has a `name`, a `key`, a `kind` and an `address`. The kind `gangolf` is the message API of Gangolf. The kind `divoid` is a user of a DiVoid server and also needs `recipient`, the number of the user, and `subject`, which starts with the tag that the receiver reads. If Selene moves to another server, change these three, store the new key with `login Selene` and start the tool again. A settings file from the version that could not send still works: Selene and Gangolf get the missing values by their names.

**F8 and F9 are debugger keys in many editors.** While the tool runs, it takes its keys away from every other program. If you need them in the editor, set other keys under `targets`, for example `key = "Pause"`. While you hold one of the keys, no other program receives any typing.

On some laptops F8 and F9 control media or brightness unless Fn is held. If nothing happens, hold Fn too, or set other keys.

A microphone name from an earlier version, such as `SC450USB: USB Audio (hw:2,0)`, still works and is now shared.

**Voices.** Each target has its own model and voice for English and for German. There is one model for now, `pokka`. Its English voices here are `en-us-f`, `en-us-f2`, `en-us-m`, `en-us-m2`, `en-gb-f`, `en-gb-m`, `en-gb-m2`, `en-gb-m3`, `en-au-m`, `en-intl-f`, `en-intl-m`, its one German voice is `de`, a man's. An English voice can speak German, with an accent, which is what Selene does:

```
[voices.Selene]
en = { model = "pokka", voice = "en-gb-f" }
de = { model = "pokka", voice = "en-gb-f" }

[voices.Gangolf]
en = { model = "pokka", voice = "en-us-m2" }
de = { model = "pokka", voice = "de" }
```

Only the voices named here are downloaded.

**Pronunciations.** A term in this list is said as an English word, also in a German sentence. The value is how it sounds, written in [IPA](https://en.wikipedia.org/wiki/Help:IPA/English), or empty for the usual English way. Upper and lower case do not count, and only whole words are found. A sound the model does not know is refused. `DiVoid` is said as one word, Dee-Void, with a light stress on the first syllable:

```
[pronunciations]
DiVoid = "dˈivɔɪd"
"Pull Request" = ""
Retry = ""
mergen = "mˈɜɹdʒən"
```

**Names.** `qwen3-asr-1.7b` and `whisper-large-v3-turbo` take `names` as a hint. `cohere-transcribe-2.0` takes no hints, so the tool corrects its text afterwards: it replaces the misheard spellings listed in `corrections`, and only by a name that is in `names`. Upper and lower case count. These are the defaults:

```
[corrections]
'Devoid(?!,? ([a-z]+ )?of )' = "DiVoid"
'devoid(?= [0-9])' = "DiVoid"
DevOrd = "DiVoid"
Gengolf = "Gangolf"
GangGov = "Gangolf"
Gangov = "Gangolf"
'Gang of(?= Audio\b|[,.!?](?!\.))' = "Gangolf"
'Game of(?= Audio\b)' = "Gangolf"
'Celine(?![- ]([^a-zäöü0-9]|(de|di|la|le|van|von) ))' = "Selene"
```

Each left side is a regular expression for whole words. To ignore upper and lower case, write `(?i:devoid)`. Some of them are also real words. They become the name only in clear places, and in doubt the text stays as heard:

| Heard | Stays as heard | Becomes the name |
|---|---|---|
| `Devoid` | before `of`: `Devoid of sense`, `Devoid, of course, of sense` | everywhere else |
| `devoid` | everywhere else: `completely devoid.` | before a number: `devoid 17` |
| `Gang of` | everywhere else: `Gang of Four` | before `Audio` and before one of `, . ! ?` |
| `Game of` | everywhere else: `Game of Chess` | before `Audio` |
| `Celine` | before a surname or a second name: `Celine Dion`, `Celine van Dam`, `Celine-Marie` | everywhere else, **also if you mean a person called Celine** |

The model does not always mishear a name in the same way, so this list grows with use. To change it, edit the table `[corrections]` in the settings file. A file written by an earlier version has no such table and uses the defaults: put the whole table above, with your changes, at its end.

## When the microphone does not work

The tool keeps trying to open a microphone it has lost, and continues by itself once it is back.

| Text | Check |
|---|---|
| `no connected microphone has the name …` | Plug it in, or choose another one with the command `microphone` |
| `… gives no sound` | Another program uses the device alone. In OBS the source must be `Audio Input Capture (PulseAudio)` or a PipeWire one, not `ALSA`. The same holds for the effect chain |

The tool keeps the microphone open while it runs, so that the first word is not cut off. Only the last 0.3 seconds are held in memory until you press a key.

## Compare the models

This counts the wrong words of every model, with the raw microphone and with the effect chain apart.

1. Write a text of a few points into `~/.local/share/gangolf-audio/reference.txt`, one line for each point.
2. Set `keep_recordings = true`.
3. Choose the effect chain with the command `microphone`, start the tool, read all points, one recording for each, and end the tool with Ctrl+C. Then choose the raw microphone with the same command, start the tool again and read all points again. **Keep this order**, of the setups and of the points: the setups are told apart by it. You can repeat a point at once, then the last try counts. Recordings of something else do not disturb.
4. End the tool with Ctrl+C and run:

```
uv run --project gangolf-audio gangolf-audio compare
```

The first run downloads the models that are missing, 4 GB for all. Do not stream meanwhile: the terminal shows what you said, and OBS changes the free video memory.

The end names the model and the setup with the fewest word errors. If it says `SETUPS NOT TOLD APART`, the folder does not hold exactly two full readings. The errors are then counted for each model only. Move recordings that do not belong out of the folder, or read again. `FAILED` means that a model could not process a recording, and its errors are not in the numbers of this model. Each model is prepared for the graphics card before its first recording, which can take a few minutes the first time. The whole result is in `~/.local/share/gangolf-audio/comparison.txt`, one file to paste or send. It contains the reference text and everything the models understood, also in recordings that fit no point. It lists which recording was taken for which point and setup: look at that list first. Different spellings of the same word, such as `Add-on` and `Addon`, are no errors.

Put the best model into the settings.

To see the text of all WAV files in any other folder, use `transcribe`. It writes a table `transcripts-<model>.csv` into the folder:

```
uv run --project gangolf-audio gangolf-audio transcribe <folder> --model whisper-large-v3-turbo
```

## First check on the laptop

These points could not be checked without the laptop:

1. Put another window in front, for example the editor. Hold F8, speak, release. The terminal shows Selene and the text, and the editor does not react to F8. Do the same with F9 and Gangolf. Selene answers, and Gangolf answers in the Twitch chat.
2. The `Model` line names the RTX 4050 and the video memory. Let OBS record beside it and look for dropped frames in its statistics.
3. Compare the models as described above.
4. Run `say` for both names while the tool and OBS run. Each is heard once, OBS records it, and the first sound comes after about a second or less. Then hold a key while `say` speaks and say nothing: no text of the voice may appear.

## Tests

```
uv run --directory gangolf-audio pytest
```
