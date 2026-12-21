# doublespeak — what was said is never quite what comes back

`doublespeak` plays with [`ntspeech`](https://github.com/NimbleTerminal/ntspeech)'s speech-to-text and text-to-speech, with no language model involved. **Telephone** speaks a sentence, transcribes what it hears, speaks that, and so on, showing how the words drift. **Parrot** says back what it heard you say.

It runs natively in the terminal on macOS and Linux. It is not part of the browser gallery yet.

## Run

```sh
NTSPEECH_MODELS_DIR=/path/to/sherpa-models task run-doublespeak
task build-doublespeak-apple && bin/doublespeak    # macOS: Apple speech as well
```

- **Telephone:** type a sentence and press `enter`, or press `ctrl+r`, say it, and press `ctrl+r` again. Each round shows what was heard, its word error rate (WER) against your original, and which voice, engine, and listener it used. Rounds rotate through the engines available (Apple, sherpa, any cloud engine with a key) and through ntspeech's catalog voices.
- **Parrot:** press `tab`. Talk, pause, and it repeats what it heard in another voice. By default it is **half-duplex**: it stops listening while it speaks, so its own voice from your speakers cannot interrupt it. With headphones, run with `--headphones` and talk over it to cut it off; the screen shows how much it had said.
- `esc` or `ctrl+c` quits; `q` quits in Parrot.

## Headless Telephone

```sh
task test-doublespeak-telephone -- --rounds 3
bin/doublespeak --telephone --script sentences.txt --rounds 5 --max-wer 0.4
```

Runs every sentence (one per line; blank lines and `#` comments are skipped; a built-in script is used without `--script`) and prints each round and a summary. Exit codes: `0` ok, `1` a final WER above `--max-wer` (default 0.5) or a failed run, `2` no speech engine available.

## Flags

| Flag | Meaning |
| :--- | :--- |
| `--telephone` | Headless Telephone over `--script`, then exit |
| `--parrot` | Start in Parrot |
| `--rounds N` | Rounds per sentence (default 5) |
| `--max-wer X` | Headless failure threshold, 0–1 (default 0.5) |
| `--headphones` | Parrot listens while speaking (barge-in) |
| `--listener ID`, `--speaker ID` | Force an engine: `apple`, `sherpa`, `elevenlabs`, `deepgram`, `cartesia`, `mistral` (listener), `fake` |
| `--voice NAME` | One catalog voice instead of rotating: `default`, `specialist`, `narrator`, `terminal`, `cybers.aria`, `cybers.jax` |
| `--local` | Never use cloud engines |
| `--models-dir DIR` | sherpa-onnx models (default `$NTSPEECH_MODELS_DIR`) |

## Engines

- **sherpa-onnx** (macOS, Linux): set `NTSPEECH_MODELS_DIR` to a folder laid out as in ntspeech's README, section "Native sherpa-onnx". Its Silero model also gives Parrot better voice detection than the built-in energy detector.
- **Apple** (macOS 26+): `task build-doublespeak-apple` builds ntspeech's Swift bridge into `doublespeak/dist/apple` and links it. The linker's warning about `ntspeech/dist/apple` not existing is harmless.
- **Cloud**: ElevenLabs, Deepgram, Cartesia, and Mistral are used when their API keys are set, unless `--local`.

## Building against ntspeech

Until `ntspeech` v0.1.0 is released, doublespeak builds against local checkouts through the repository's git-ignored `go.work`, which needs these lines alongside the others:

```
use (
	../ntspeech
	../ntspeech/sherpa
	./doublespeak
)
```

so its `go.mod` does not list ntspeech, and it is not part of `task ci`. `task check-doublespeak` (and `task check-doublespeak-apple` on macOS) is its gate.
