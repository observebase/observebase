from typing import Any, Literal

from pydantic import BaseModel

SERVER_DEFAULT = "server default"
DEFAULT_INVESTIGATION_LOOP = True
DEFAULT_FINDING_GROUNDING = "enforce"
DEFAULT_INVESTIGATION_BRIEF = "on"


class LoopOptions(BaseModel):
    investigation_loop: bool | None = None
    finding_grounding: Literal["off", "enforce"] | None = None
    investigation_brief: Literal["on", "off"] | None = None
    code_mode: bool | None = None

    @property
    def effective_loop(self) -> bool:
        return DEFAULT_INVESTIGATION_LOOP if self.investigation_loop is None else self.investigation_loop

    @property
    def effective_grounding(self) -> str:
        return self.finding_grounding or DEFAULT_FINDING_GROUNDING

    @property
    def effective_brief(self) -> str:
        return self.investigation_brief or DEFAULT_INVESTIGATION_BRIEF

    def grounding_note(self) -> str:
        source = "as given" if self.finding_grounding else "the adapter's default"
        return f"finding grounding: {self.effective_grounding} ({source}); causes are scored and banded only with enforce"

    def code_mode_note(self) -> str:
        if self.code_mode is None:
            return f"code mode: {SERVER_DEFAULT}, not sent, so the agent has no run_code"
        return f"code mode: {str(self.code_mode).lower()} (as given)"

    def loop_note(self) -> str:
        return f"investigation loop: {str(self.effective_loop).lower()}, preflight sweep: {self.effective_brief}"

    def server_settings(self) -> dict[str, Any]:
        return {
            "investigation_loop": self.effective_loop,
            "finding_grounding": self.effective_grounding,
            "investigation_brief": self.effective_brief,
            "code_mode": self.code_mode,
        }

    def recorded_loop_settings(self) -> dict[str, Any]:
        return {
            **self.server_settings(),
            "code_mode": SERVER_DEFAULT if self.code_mode is None else self.code_mode,
        }
