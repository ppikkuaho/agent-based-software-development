"""A stand-in for OpenAI's service on this machine, for the tests beside it. It follows Freehand's code and OpenAI's
documentation: nobody has a recording of the real one yet, so it cannot show where that differs. It is strict: what the
documentation does not allow, and each request without the sign-in, is an error, which it remembers and the test shows.
Its name begins with test_ so that core/build.sh leaves it out."""
import http.server
import json
import sys
import threading
import time
import uuid

LIMIT = 429, "subscription_sharing_usage_limit_exceeded", "The plan is used up."
REFUSED = 401, "invalid_token", "The sign-in has ended."
INVALID_USER = 401, "subscription_sharing_invalid_user", "The user is not valid."


def think(text, *commands, **usage):
    """An answer as a real one is: a thought that only OpenAI can read, a message, and the calls."""
    mark = uuid.uuid4().hex
    return {"output": [
        {"type": "reasoning", "id": f"rs_{mark}", "summary": [], "encrypted_content": f"sealed {mark}"},
        {"type": "message", "id": f"msg_{mark}", "role": "assistant", "status": "completed",
         "content": [{"type": "output_text", "text": text, "annotations": []}]},
        *({"type": "function_call", "id": f"fc_{n}_{mark}", "call_id": f"call_{n}_{mark}", "name": "bash", "status": "completed",
           "arguments": json.dumps({"command": c})} for n, c in enumerate(commands))],
        "usage": {"input_tokens": 1000, "input_tokens_details": {"cached_tokens": 700, "cache_write_tokens": 200},
                  "output_tokens": 50, "output_tokens_details": {"reasoning_tokens": 20}, **usage}}


def mistakes(body, headers):
    """What the service would not take."""
    items, open_calls = body["input"], []
    for i in items:
        kind = i.get("type")
        if kind == "function_call":
            open_calls.append(i["call_id"])
        elif kind == "function_call_output" and i["call_id"] in open_calls:
            open_calls.remove(i["call_id"])
        elif open_calls and kind != "reasoning" or not (
                kind == "reasoning" and i["encrypted_content"].startswith("sealed ")
                or kind == "message" and i["role"] in ("user", "assistant", "developer")
                and all(p["type"] == ("output_text" if i["role"] == "assistant" else "input_text") for p in i["content"])):
            yield f"an item in the wrong form or place: {i}"
    if open_calls:
        yield f"calls without a result: {open_calls}"
    if any("id" in i for i in items) or "max_output_tokens" in body or "session_id" not in headers or (
            body["stream"], body["store"], body["include"]) != (True, False, ["reasoning.encrypted_content"]):
        yield f"not as the sign-in with ChatGPT needs it: {({**body, 'input': len(items)})}"
    if "secret" in json.dumps(body) + str(headers):
        yield "a secret that is not the sign-in"


class Service:
    """The answers of *test* have what think() gives, or (status, code, words) for a refusal. Its list asked gets the time
    and the items."""

    def __init__(self, test):
        self.models, self.wrong, self.signed = [], [], 0        # which was asked with which effort; how often it was renewed
        service = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_POST(self):
                data = self.rfile.read(int(self.headers["Content-Length"])).decode()
                if self.path == "/api/accounts/oauth/token":
                    if f"refresh_token=refresh-{service.signed}&" not in data:
                        service.wrong.append(f"renewed with {data}")
                    service.signed += 1
                    return self.reply(200, json.dumps({"access_token": f"access-{service.signed}", "expires_in": 3600,
                                                       "refresh_token": f"refresh-{service.signed}"}))
                wrong = [*mistakes(body := json.loads(data), self.headers)] if self.path == "/v1/responses" else [self.path]
                if self.headers["Authorization"] != f"Bearer access-{service.signed}":
                    wrong.append(f"signed with {self.headers['Authorization']}")
                service.wrong += wrong
                answer = (400, "invalid_request_error", str(wrong)) if wrong else test.answers.pop(0)
                answer = answer() if callable(answer) else answer
                if isinstance(answer, tuple):
                    return self.reply(answer[0], json.dumps({"error": {"code": answer[1], "message": answer[2]}}))
                test.asked.append((time.time(), json.dumps(body["input"])))
                service.models.append((body["model"], body["reasoning"]["effort"]))
                done = {"model": body["model"], "status": "completed", **answer}
                events = [{"type": "response.created", "response": {"status": "in_progress"}},
                          *({"type": "response.output_item.done", "output_index": n, "item": i} for n, i in enumerate(answer["output"])),
                          {"type": "response.completed", "response": done}]
                self.reply(200, "".join(f"event: {e['type']}\ndata: {json.dumps(e)}\n\n" for e in events))

            def reply(self, status, text):
                self.send_response(status)
                self.end_headers()
                self.wfile.write(text.encode())
        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def close(self):
        self.server.shutdown()
        self.server.server_close()

    def program(self, build, file):
        """core-freehand, but this service in the place of OpenAI, and a moment in the place of the minute that it waits."""
        address = f"http://127.0.0.1:{self.server.server_port}"
        file.write_text(f"#!{sys.executable} -I\nimport os, sys\n"
                        f"sys.path.insert(0, {str(build / 'freehand')!r})\nimport turn, makers\n"
                        f"os.environ['FREEHAND_AUTH_BASE'] = {address!r}\n"
                        f"makers.OpenAI.address, makers.AGAIN_S = {address + '/v1'!r}, 0.2\nsys.exit(turn.main(*sys.argv[1:]))\n")
        file.chmod(0o700)

    def sign_in(self, folder, plan=True):
        """What Freehand's sign-in leaves there, also if the user did not allow the use of the *plan*. The secret has
        run out, so it has to be renewed first."""
        folder.mkdir(exist_ok=True)
        (folder / "new").write_text(json.dumps({"active": "me", "accounts": {"me": {
            "client_id": "client", "access_token": "old", "refresh_token": f"refresh-{self.signed}", "expires_at": 0,
            "scopes": ["chatgpt.tokens.use.direct"] if plan else [], "plan_usage": plan}}}))
        (folder / "new").rename(folder / "auth.json")
