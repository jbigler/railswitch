"""railswitch-transcribe (docs/recordings.md): one recorded request's video.

    transcribe.py analyze /in/video.webm /out
        writes /out/analysis.json and /out/recording.webm (the video
        remuxed so a player can seek it)
    transcribe.py frames /in/video.webm /out <seconds>...
        writes /out/1.jpg, /out/2.jpg, ... 1280 px wide, one per time

analysis.json: {"duration_ms", "segments": [{"start_ms", "end_ms", "text"}],
"scenes_ms": [...]}. The host reads everything here as hostile: it checks
the names, sizes and values itself and writes request.md.
"""

import json
import os
import re
import shutil
import subprocess
import sys

RATE = 16000
SCENE = 0.25  # ffmpeg's scene score above which the picture changed
MAX_SEGMENT = 20.0  # seconds: Parakeet does best on short parts


def run(args, **kw):
    return subprocess.run(args, check=True, **kw)


def duration_ms(video):
    out = run(["ffprobe", "-v", "error", "-show_entries", "format=duration",
               "-of", "default=noprint_wrappers=1:nokey=1", video],
              capture_output=True, text=True).stdout.strip()
    try:
        return int(float(out) * 1000)
    except ValueError:
        # MediaRecorder's WebM often declares no duration: decode it.
        err = run(["ffmpeg", "-v", "info", "-i", video, "-f", "null", "-"],
                  capture_output=True, text=True).stderr
        times = re.findall(r"time=(\d+):(\d+):(\d+(?:\.\d+)?)", err)
        if not times:
            raise SystemExit("the video has no readable duration")
        h, m, s = times[-1]
        return int((int(h) * 3600 + int(m) * 60 + float(s)) * 1000)


def has_audio(video):
    out = run(["ffprobe", "-v", "error", "-select_streams", "a", "-show_entries", "stream=index",
               "-of", "csv=p=0", video], capture_output=True, text=True).stdout
    return out.strip() != ""


def audio(video):
    import numpy as np
    if not has_audio(video):
        # Recorded without a microphone: silence, so no segments.
        return np.zeros(0, dtype=np.float32)
    raw = run(["ffmpeg", "-v", "error", "-i", video, "-vn", "-ac", "1", "-ar", str(RATE),
               "-f", "s16le", "-"], capture_output=True).stdout
    return np.frombuffer(raw, dtype=np.int16).astype(np.float32) / 32768.0


def segments(samples):
    import sherpa_onnx
    vad = sherpa_onnx.VadModelConfig()
    vad.silero_vad.model = "/models/silero_vad.onnx"
    vad.silero_vad.min_silence_duration = 0.5
    vad.silero_vad.min_speech_duration = 0.25
    vad.silero_vad.max_speech_duration = MAX_SEGMENT
    vad.sample_rate = RATE
    window = vad.silero_vad.window_size
    detector = sherpa_onnx.VoiceActivityDetector(vad, buffer_size_in_seconds=MAX_SEGMENT + 10)
    rec = sherpa_onnx.OfflineRecognizer.from_transducer(
        encoder="/models/parakeet/encoder.int8.onnx", decoder="/models/parakeet/decoder.int8.onnx",
        joiner="/models/parakeet/joiner.int8.onnx", tokens="/models/parakeet/tokens.txt",
        model_type="nemo_transducer", num_threads=4)
    out = []

    def drain():
        while not detector.empty():
            seg = detector.front
            stream = rec.create_stream()
            stream.accept_waveform(RATE, seg.samples)
            rec.decode_stream(stream)
            text = stream.result.text.strip()
            if text:
                start = seg.start / RATE
                out.append({"start_ms": int(start * 1000),
                            "end_ms": int((start + len(seg.samples) / RATE) * 1000),
                            "text": text})
            detector.pop()

    for i in range(0, len(samples), window):
        detector.accept_waveform(samples[i:i + window])
        drain()
    detector.flush()
    drain()
    return out


def scenes(video):
    err = run(["ffmpeg", "-v", "info", "-i", video, "-an", "-vf",
               f"select='gt(scene,{SCENE})',showinfo", "-f", "null", "-"],
              capture_output=True, text=True).stderr
    return [int(float(t) * 1000) for t in re.findall(r"pts_time:(\d+(?:\.\d+)?)", err)]


def analyze(video, out):
    # Copy into a file with cues, so the Requests tab's player can seek.
    run(["ffmpeg", "-v", "error", "-y", "-i", video, "-c", "copy", f"{out}/recording.webm"])
    doc = {"duration_ms": duration_ms(f"{out}/recording.webm"),
           "segments": segments(audio(video)), "scenes_ms": scenes(video)}
    with open(f"{out}/analysis.json", "w") as f:
        json.dump(doc, f)


def frames(video, out, times):
    last = None
    for n, t in enumerate(times, 1):
        path = f"{out}/{n}.jpg"
        run(["ffmpeg", "-v", "error", "-y", "-ss", f"{float(t):.3f}", "-i", video,
             "-frames:v", "1", "-vf", "scale=1280:-2", "-q:v", "5", path])
        if os.path.exists(path):
            continue
        # past the last picture (a recording of snapshots ends on one, and
        # its sound runs on): that picture, decoded once
        if last is None:
            last = f"{out}/last.jpg"
            run(["ffmpeg", "-v", "error", "-y", "-i", video, "-an", "-vf", "scale=1280:-2",
                 "-q:v", "5", "-update", "1", last])
        if os.path.exists(last):
            shutil.copyfile(last, path)
    if last is not None and os.path.exists(last):
        os.remove(last)


def main(argv):
    if len(argv) >= 3 and argv[0] == "analyze":
        analyze(argv[1], argv[2])
    elif len(argv) >= 3 and argv[0] == "frames":
        frames(argv[1], argv[2], argv[3:])
    else:
        raise SystemExit(__doc__)


if __name__ == "__main__":
    main(sys.argv[1:])
