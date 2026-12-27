"""Which maker a model belongs to, and all that differs between the makers: nobody else asks who the maker is."""
import contextlib
import shlex
import sys
import time
from pathlib import Path

import claude
from freehand import session
from freehand.runtime import agent as freehand, auth, providers

GUI2 = Path.home() / ".local/share/gui2"                # not in the home of core, which the nightly copy takes along
AGAIN_S = 60
providers.PROVIDERS |= {"claude": claude.Claude, "claude-astra": claude.Astra}


class Claude:
    ends_the_turn = frozenset()                         # its used-up plan has the code of OpenAI's, and the turn waits for it

    def prepare(self):
        """What config.json has for this maker."""
        claude.used_up().parent.mkdir(parents=True, exist_ok=True)  # or the time could not be written, and each answer paid
        return {"provider": "claude", "api_base": claude.Claude.api_base, "auth": "none",
                "claude": {"program": str(GUI2 / "claude-program"), "config_dir": str(GUI2 / "claude")}}

    def credentials(self, force_refresh):
        return None, "claude"                           # the program signs its own calls

    def why(self, exc):
        """What the agent says while nobody answers."""
        return str(exc) if isinstance(exc, auth.NeedLogin) else freehand.error_detail(exc.body)

    def until_the_plan_is_back(self):
        """Seconds, if the shared file says that the plan is used up and names a time within the next minute."""
        with contextlib.suppress(OSError, ValueError):
            if 0 < (left := float(claude.used_up().read_text()) - time.time()) < AGAIN_S:
                return left
        return AGAIN_S

    def apply_window(self, agent):
        agent.provider.apply_window(agent)

    def can_ask_itself(self, request):
        """Whether the agent itself can write its summary, so that what it reads for it comes from the cache."""
        return request.provider.branches(request)


class Astra(Claude):
    """Through the same program, but a refusal of the router ends the turn, unless it names at most a minute. That is waited
    out, as where nobody answers."""
    ends_the_turn = frozenset({claude.ROUTER_REFUSED})

    def prepare(self):
        return {**super().prepare(), "provider": "claude-astra", "api_base": claude.Astra.api_base,
                "context_window": 272_000,              # with which OpenAI's own Codex works with it; the program says 1,000,000
                # The program reports Opus prices for this name. Use OpenAI's list of 27 December 2026 instead.
                "pricing_per_token": {"input": 8e-6, "cached_input": 0.40e-6, "output": 40e-6, "long_above": 272_000,
                                      "long": {"input": 16e-6, "cached_input": 0.80e-6, "output": 60e-6}},
                "request_max_retries": 0, "stream_max_retries": 0}

    def until_the_plan_is_back(self):
        return AGAIN_S


class OpenAI:
    """Only with the ChatGPT sign-in, in a folder of its own: a key would be paid for beside the plan."""
    address, folder = providers.Responses.api_base, GUI2 / "chatgpt"
    # The codes with which neither waiting nor signing in helps, whatever the status. At the limit OpenAI wants no more requests.
    ends_the_turn = {"subscription_sharing_user_not_eligible", "subscription_sharing_unsupported_capability",
                     "subscription_sharing_route_not_supported", freehand.USAGE_LIMIT_CODE}

    @property
    def sign_in(self):
        """The command that helps now. OpenAI may not ask a client that it knows for the plan again: then a new one signs in."""
        account = auth.Store(self.folder).active() or {}
        anew = " --new-account" if account.get("refresh_token") and not account.get("plan_usage") else ""
        return (f"Sign in with: FREEHAND_HOME={shlex.quote(str(self.folder))} PYTHONPATH="
                f"{shlex.quote(str(Path(session.__file__).parents[1]))} PYTHONUNBUFFERED=1 "    # or the link comes too late
                f"{shlex.quote(sys.executable)} -P -m freehand login{anew}")

    def prepare(self):
        return {"provider": providers.RESPONSES, "api_base": self.address, "auth": "chatgpt"}

    def credentials(self, force_refresh):
        """Not Freehand's, which looks in FREEHAND_HOME. Only a secret called "chatgpt" is renewed after a 401."""
        store = auth.Store(self.folder)
        try:
            if not store.has_login():                   # also with a sign-in that does not allow the use of the plan
                raise auth.NeedLogin("ChatGPT is not signed in for the use of its plan")
            return store.access_token(force_refresh), "chatgpt"
        except auth.NeedLogin as exc:                   # Freehand's own words go on with a command for another folder
            raise auth.NeedLogin(f"{str(exc).partition(';')[0]}. {self.sign_in}") from None

    def why(self, exc):
        said = str(exc) if isinstance(exc, auth.NeedLogin) else freehand.error_detail(exc.body)
        refused = isinstance(exc, freehand.ModelError) and exc.status == 401
        return f"ChatGPT refused the sign-in ({said}). {self.sign_in}" if refused else said

    def until_the_plan_is_back(self):
        return AGAIN_S                                  # only for the sign-in or the service: a used-up plan ends the turn

    def apply_window(self, agent):
        agent.cfg["context_window"] = session.context_window(agent.cfg["model"])    # None if Freehand does not know it

    def can_ask_itself(self, request):
        return True                                     # each call sends the whole conversation


MAKERS = {"claude-": Claude(), "gpt-": OpenAI()}
ASTRA = Astra()


def of(model):
    if model == claude.ASTRA:                           # the whole name: it begins as Claude's do
        return ASTRA
    for beginning, maker in MAKERS.items():
        if model.startswith(beginning):
            return maker
    sys.exit(f"The model {model} belongs to no maker that GUI 2 has: its name begins with none of {', '.join(MAKERS)}.")
