# doublespeak — what was said is never quite what comes back

`doublespeak` plays with [`ntspeech`](https://github.com/NimbleTerminal/ntspeech)'s speech-to-text and text-to-speech, with no language model involved. **Telephone** speaks a sentence, transcribes what it hears, speaks that, and so on, showing how the words drift. **Parrot** says back what it heard you say.

It runs natively in the terminal on macOS and Linux. It is not part of the browser gallery yet.

## Run

```sh
NTSPEECH_MODELS_DIR=/path/to/sherpa-models task run-doublespeak
task build-doublespeak-apple && bin/doublespeak    # macOS: Apple speech as well
```

- **Telephone:** type a sentence and press `enter`, or press `ctrl+r`, say it, and press `ctrl+r` again. Each round shows what was heard, its word error rate (WER) against your original, and which voice, engine, and listener it used. Rounds rotate through the engines available (Apple, sherpa, any cloud engine with a key) and through ntspeech's catalog voices.
- **Parrot:** press `tab`. Talk, pause, and it repeats what it heard in another voice. By default it is **half-duplex**: it stops listening while it speaks, so its own voice from your speakers cannot interrupt it. With headphones, run with `--headphones` and talk over it to cut it off; the screen shows how much it had said, or just for how long it spoke if the engine gives no word timings.
- `esc` or `ctrl+c` quits; `q` quits in Parrot.

## Latency

- **Telephone, each round:** `speak: first audio 140 ms · done 310 ms · 1.9 s of audio (rtf 0.16) · transcribe 220 ms`. *First audio* is how long synthesis took to produce its first audio, *done* how long it took in all, and *rtf* that time divided by the audio's length (below 1 is faster than real time). *Transcribe* is how long the listener took to produce its final transcript. Telephone hands the listener the recorded audio as fast as it will take it, so these are processing speeds, not how responsive a live conversation would feel.
- **Telephone, each run:** one line per speaker engine with its medians (`sherpa  median first audio 846 ms · done 846 ms · rtf 0.39 · 6 rounds`), and one for the listener, under the rounds (and before the headless summary). A round that produced no audio shows its first audio as `–` and is left out of that median.
- **Parrot, each reply:** `replied 420 ms after transcript, audible +60 ms (+550 ms end-of-turn wait)`. *Replied* runs from the reply starting (when your transcript arrived, or when the previous reply ended if yours was queued) to its first synthesized audio; *audible* from that audio reaching the output to the output starting to play it. The *end-of-turn wait* is the silence Parrot waits for before deciding you have finished: a setting, not a measurement. A listener that detects the end of turn itself, such as Deepgram Flux, decides instead, and the line says so rather than showing a wait. A part that was not measured, such as the reply time of a reply cut off before any audio, is left out rather than shown as 0. Nothing measures the instant you stopped talking, so doublespeak does not claim a figure for it.

## Headless Telephone

```sh
task test-doublespeak-telephone -- --rounds 3
bin/doublespeak --telephone --script sentences.txt --rounds 5 --max-wer 0.4    # after task build-doublespeak
```

Runs every sentence (one per line; blank lines and `#` comments are skipped; a built-in script is used without `--script`) and prints each round and a summary. `bin/doublespeak` exits with:

| Code | Meaning |
| :--- | :--- |
| `0` | Every final WER was within `--max-wer` (default 0.5) |
| `1` | A final WER was above it, a run failed, or the script had no sentences |
| `2` | No speech engine available, or the one asked for could not be used; CI can treat this as skipped |
| `64` | A mistake on the command line, including an unknown engine or a cloud engine with `--local` |

`task` reports its own code (201) for any failure; `task --exit-code test-doublespeak-telephone` passes these through.

## Flags

| Flag | Meaning |
| :--- | :--- |
| `--telephone` | Headless Telephone, then exit |
| `--script FILE` | Headless sentences, one per line (default: a built-in script) |
| `--parrot` | Start in Parrot |
| `--rounds N` | Rounds per sentence (default 5) |
| `--max-wer X` | Headless failure threshold, 0–1 (default 0.5) |
| `--headphones` | Parrot listens while speaking (barge-in) |
| `--listener ID`, `--speaker ID` | Force an engine: `apple`, `sherpa`, `elevenlabs`, `deepgram`, `cartesia` (speaker only), `mistral` (listener only), `fake` |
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
