from contextlib import contextmanager
import os
import sys
from threading import Event, Thread

from .config import WINDOWS


TTY = not WINDOWS and sys.stdout.isatty() and os.environ.get("TERM") != "dumb"
COLOR = TTY and "NO_COLOR" not in os.environ


def paint(message, color):
    return f"\033[{color}m{message}\033[0m" if COLOR else message


@contextmanager
def menu_screen():
    interactive = TTY and sys.stdin.isatty()
    if interactive:
        print("\033[?1049h", end="", flush=True)
    try:
        yield interactive
    finally:
        if interactive:
            print("\033[?1049l", end="", flush=True)


@contextmanager
def activity(message):
    if not TTY:
        print(f"{message}…", file=sys.stderr)
        yield
        return

    stop = Event()

    def animate():
        while not stop.is_set():
            for frame in "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏":
                print(f"\r{paint(frame, '95')} {message}…", end="", flush=True)
                if stop.wait(0.08):
                    return

    worker = Thread(target=animate, daemon=True)
    worker.start()
    try:
        yield
    finally:
        stop.set()
        worker.join()
        print("\r\033[2K", end="", flush=True)
