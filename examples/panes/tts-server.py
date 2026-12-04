# /// script
# requires-python = ">=3.10,<3.13"
# dependencies = ["vieneu", "soundfile"]
# ///
# VieNeu-TTS (github.com/pnnbao97/VieNeu-TTS) on 127.0.0.1:8766: POST text, get WAV. Started by tts.
import io, re
from pathlib import Path
from http.server import BaseHTTPRequestHandler, HTTPServer

import soundfile
from vieneu import Vieneu

VOICE = "Mỹ Duyên"  # female, southern; Vieneu().list_preset_voices() lists the others
REF = Path(__file__).with_name("voice.wav")  # cloned reference voice, used when present
SAD = Path(__file__).with_name("voice-sad.wav")  # same voice, sad delivery: used for sentences with <sigh>
VOICE_ARGS = {"ref_audio": str(REF)} if REF.exists() else {"voice": VOICE}
CUES = {"laugh": "[cười]", "sigh": "[thở dài]", "breath": "[hắng giọng]"}
tts = Vieneu()


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):  # health check
        self.send_response(204)
        self.end_headers()

    def do_POST(self):
        text = self.rfile.read(int(self.headers["Content-Length"])).decode()
        args = {"ref_audio": str(SAD)} if "<sigh>" in text and SAD.exists() else VOICE_ARGS
        text = re.sub(r"<(laugh|sigh|breath)>", lambda m: CUES[m[1]], text)
        out = io.BytesIO()
        soundfile.write(out, tts.infer(text, **args), tts.sample_rate, format="WAV", subtype="PCM_16")
        self.send_response(200)
        self.send_header("Content-Type", "audio/wav")
        self.send_header("Content-Length", str(out.getbuffer().nbytes))
        self.end_headers()
        self.wfile.write(out.getvalue())


HTTPServer(("127.0.0.1", 8766), Handler).serve_forever()  # one at a time: the model is not thread safe
