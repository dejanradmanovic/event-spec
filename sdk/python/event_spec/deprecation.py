"""The ``deprecated`` marker that generated code puts on deprecated events.

Type checkers and editors see the standard decorator, ``warnings.deprecated`` (Python 3.13
and later) or its ``typing_extensions`` backport, so a call to a deprecated event is
reported where it is written. At runtime it only records the message on the function
(``__deprecated__``) and warns nothing, like the deprecation markers the other event-spec
SDKs generate. ``ValidationHook`` reports deprecated events at runtime.
"""

from __future__ import annotations

import sys
from collections.abc import Callable
from typing import TYPE_CHECKING, Any, TypeVar

if TYPE_CHECKING:
    if sys.version_info >= (3, 13):
        from warnings import deprecated
    else:
        from typing_extensions import deprecated
else:
    _F = TypeVar("_F", bound=Callable[..., Any])

    def deprecated(message: str, /) -> Callable[[_F], _F]:
        def mark(fn: _F) -> _F:
            fn.__deprecated__ = message
            return fn

        return mark


__all__ = ["deprecated"]
