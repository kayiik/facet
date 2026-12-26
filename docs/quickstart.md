# Make your first clip

You can render a two-second MP4 with two title cards and a chime from the
command line. Once the components are installed, this exercise runs locally
without a model, provider account or API key.

## Check the installation

Follow the [terminal installation steps](installation.md#install-the-cli), then
open a new terminal in an empty folder and run:

```sh
facet version
facet components
```

The clip uses FFmpeg, FFprobe, Node.js, the browser and the Remotion composer.
Run `facet install defaults` if any of those components are missing. The
installer may download files. Keep the terminal in the same folder throughout.

## Generate the soundtrack

Save the following JSON as `chime.json`.

```json
{"kind":"chime","duration_seconds":2,"seed":7,"output_path":"chime.wav"}
```

```sh
facet tools run sfx_generate --input chime.json
```

Play `chime.wav` to hear the generated sound.

## Render two shots

Save the following JSON as `movie.json`. The first card starts at zero and
the second appears one second later.

```json
{
  "width": 640, "height": 360, "fps": 30,
  "audio_path": "chime.wav",
  "cuts": [
    {"id":"intro","type":"hero_title","text":"First cut","subtitle":"Made locally","in_seconds":0,"out_seconds":1},
    {"id":"count","type":"stat_card","stat":"60","label":"frames","in_seconds":1,"out_seconds":2}
  ],
  "output": "first-cut.mp4"
}
```

```sh
facet tools run video_compose --input movie.json
```

Open `first-cut.mp4`. Check that both cards appear in order and the chime
is audible. If the command fails, inspect the error in the JSON response.
For a missing input, confirm that `chime.wav` is in the current folder.

## Inspect the result

Save this as `probe.json`.

```json
{"input":"first-cut.mp4"}
```

```sh
facet tools run media_probe --input probe.json
```

Look for a 640 × 360 video stream at 30 frames per second and one audio
stream. The audio encoder can add a few milliseconds to the file duration.

To try your own edit, change the title and output filename in `movie.json`,
then run the composition command again. For agent-driven production,
[connect OpenCode v2](opencode.md) and start a new agent session.
