"""Names that the model's service must not get: words stand for them in what is sent, and commands get them back."""
from __future__ import annotations

import hashlib
import json
import os
import re
import subprocess
import unicodedata
import uuid
from functools import lru_cache
from itertools import groupby, product
from typing import TYPE_CHECKING, Any, Callable

from . import compaction, imagefiles, providers

if TYPE_CHECKING:
    from .agent import Agent

GIVEN: list[str] = json.loads(os.environ.pop("GUI2_NAMES", "[]"))      # popped: what a command starts has no names
HOME = "/Users/"                        # a name after it is taken out only there
# A letter as it is, in two parts as some folder names have it, as Git quotes a path, and as JSON escapes it.
SPELLINGS: tuple[Callable[[str], str], ...] = (
    str, lambda c: unicodedata.normalize("NFD", c),
    lambda c: c if c.isascii() else "".join(f"\\{b:03o}" for b in c.encode()), lambda c: json.dumps(c)[1:-1])
# What the service itself reads, made or signed: with a word in it, it would refuse the request.
FIXED = {"type", "role", "status", "phase", "name", "id", "call_id", "tool_use_id", "tool_call_id", "media_type", "data",
         "thought_signature"}
# A run of letters and digits in a name has a word, here without its last digits, which say what was a capital. What is
# between the runs has none and stays, so the model sees what the shell will treat specially. With it the small and the
# capital form of each letter.
Part = tuple[str, list[tuple[str, str]]]


class Names:
    def __init__(self, agent: Agent) -> None:
        if GIVEN and agent.cfg.get("provider") in (providers.CLAUDE, providers.COPILOT):
            raise ValueError("names cannot be kept from a service whose own program makes the calls")
        if "names" in agent.meta and not GIVEN:
            raise ValueError("this conversation was begun with names to keep from the service, and GUI2_NAMES has none now")
        while GIVEN and "names" not in agent.meta:      # kept with the conversation: its words hold in every later turn
            chance = uuid.uuid4().hex
            look = subprocess.run(["git", "-c", "core.hooksPath=/dev/null", "grep", "--no-index", "-qF",
                                   *(f"-e{w}" for w in runs(spelled(chance, GIVEN))), "."],
                                  cwd=agent.cfg["workdir"], stderr=subprocess.PIPE)
            if look.returncode > 1:
                raise ValueError(f"cannot look for the words in the project: {look.stderr.decode()}")
            if look.returncode:                         # no file has one of them
                agent.meta["names"] = chance
        if GIVEN:       # with those of earlier turns: the conversation has them, and hostname can change with the network
            agent.meta["names_given"] = sorted({*GIVEN, *agent.meta.get("names_given", [])})
        names = spelled(agent.meta["names"], agent.meta["names_given"]) if GIVEN else {}
        self.names, self.words = [*names.values()], runs(names)
        # A word that is there already comes first, so nothing in it is taken for a name.
        self.find = re.compile("|".join([f"{w}[0-9a-f]{{{size(s)}}}" for w, s in self.words.items()]
                                        + [f"({pattern})" for pattern in names]))
        self.text = lru_cache(4096)(self._text)         # every call sends the whole conversation again

    def _text(self, text: str) -> str:
        def word(m: re.Match[str]) -> str:
            if not m.lastindex:
                return m[0]
            made, at = "", 0
            for name, letters in self.names[m.lastindex - 1]:
                capitals, start = 0, at
                for small, capital in letters:
                    is_small = m[0].startswith(small, at)
                    capitals = capitals * 2 + (not is_small)
                    at += len(small if is_small else capital)
                made += f"{name}{capitals:0{size(letters)}x}" if name else m[0][start:at]
            return made
        return self.find.sub(word, text) if self.words else text

    def back(self, command: str) -> str:
        """The command with the names in the place of their words."""
        def name(m: re.Match[str]) -> str:
            letters = self.words.get(m[1], [])
            digits, rest = m[2][:size(letters)], m[2][size(letters):]
            if not letters or len(digits) < size(letters):
                return m[0]
            bits = f"{int(digits, 16):0{len(letters)}b}"[-len(letters):]
            return "".join(pair[bit == "1"] for pair, bit in zip(letters, bits)) + rest
        return re.sub("(owner[0-9a-f]{6})([0-9a-f]*)", name, command) if self.words else command

    def out(self, value: Any, key: str = "", fixed: set[str] = FIXED) -> Any:
        """Messages without the names, in the format of any service."""
        if not self.words or key in fixed:
            return value
        if isinstance(value, str):
            if key in ("url", "image_url") and value.startswith("data:"):
                return value
            if key == "arguments":                      # JSON in a string, so its text can be escaped
                try:
                    return json.dumps(self.out(json.loads(value), fixed=set()), ensure_ascii=False)
                except ValueError:
                    pass
            return self.text(value)
        if isinstance(value, list):
            return [self.out(v, key, fixed) for v in value]
        if isinstance(value, dict) and not (fixed and (value.get("signature") or value.get("encrypted_content"))):
            return {k: self.out(v, k, set() if k == "input" else fixed) for k, v in value.items()}
        return value

    def request(self, agent: Any) -> Any:
        """What a call sends of this agent, or of its request for a summary. Everything else stays the agent's."""
        if not self.words:
            return agent
        request = compaction.SummaryRequest(agent)
        del request.__dict__["cfg"], request.__dict__["request_ends"]
        provider = agent.provider
        items = imagefiles.outgoing(agent, provider.name)       # now, because a picture is found by its real path
        if provider.name == providers.ANTHROPIC:
            items = provider.materialize_images(items, agent.cfg["workdir"])
        request.items, request.prompt = self.out(items), self.text(agent.prompt)
        request.tools = [{**t, "description": self.text(t["description"])} for t in agent.tools]
        request.__dict__["steerable"] = False                   # typing would reach the running answer past this place
        return request


def spelled(chance: str, given: list[str]) -> dict[str, list[Part]]:
    """What finds each name in each spelling, the longest first, and the parts of what it finds."""
    names = {}
    for name in sorted(given, key=lambda n: (-len(n.removeprefix(HOME)), n)):
        for spell in SPELLINGS:
            letters = [(spell(c.lower()), spell(c.upper())) for c in unicodedata.normalize("NFC", name.removeprefix(HOME))]
            # Escaped, a letter like ß has other parts than its capitals SS. Then each is a spelling of its own.
            for form in product(*([(a, b)] if [k for k, _ in split(a)] == [k for k, _ in split(b)] else [(a, a), (b, b)]
                                  for a, b in letters)):
                pattern = "".join(f"(?:{re.escape(a)}|{re.escape(b)})" for a, b in form)
                pairs = [(kept, a, b) for small, capital in form for (kept, a), (_, b) in zip(split(small), split(capital))]
                parts: list[Part] = []
                for kept, group in groupby(pairs, key=lambda p: bool(p[0])):
                    run = [(a, b) for _, a, b in group]
                    parts.append(("" if kept else "owner" + hashlib.sha256(f"{chance}{run}".encode()).hexdigest()[:6], run))
                names[(r"(?<=/[Uu][Ss][Ee][Rr][Ss]/)" if name.startswith(HOME) else "") + pattern] = parts
    return names


def split(text: str) -> list[tuple[str, str]]:
    """Its runs of letters, their accents and digits, each after an empty string, and what is between them, twice."""
    return [("" if word else run, run) for word, group in groupby(text, lambda c: unicodedata.category(c)[0] in "LMN")
            for run in ["".join(group)]]


def runs(names: dict[str, list[Part]]) -> dict[str, list[tuple[str, str]]]:
    return {word: letters for parts in names.values() for word, letters in parts if word}


def size(letters: list[tuple[str, str]]) -> int:
    return (len(letters) + 3) // 4
