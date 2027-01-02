#!/usr/bin/env python3
"""A terminal for tests: runs a command in one, types, and says what the screen shows.

    screen = Terminal(["bash", "script.sh"], cols=80, rows=30)
    screen.wait("PostgreSQL")     # until the screen shows this text
    screen.type(DOWN + ENTER)
    screen.finish()               # the exit status
    screen.text()                 # the lines of the screen

It knows only what our scripts send, and stops at any other sequence: a new one has to
be added here on purpose. Linux only, without packages.
"""
import codecs
import fcntl
import html
import itertools
import os
import pty
import re
import select
import signal
import struct
import termios
import time

UP, DOWN, LEFT, ENTER, ESCAPE, CTRL_C, CTRL_D = "\x1b[A", "\x1b[B", "\x1b[D", "\r", "\x1b", "\x03", "\x04"
SEQUENCE = re.compile(r"\x1b\[(\??)([0-9;]*)([A-Za-z])")


class Terminal:
    def __init__(self, command, cols=80, rows=30, env=None):
        self.cols, self.rows = cols, rows
        self.screen = [[(" ", "")] * cols for _ in range(rows)]
        self.scrolled = []
        self.x = self.y = 0
        self.style, self.cursor, self.pending, self.raw = "", True, "", ""
        self.status, self.settling = None, False
        # A line with one of these goes on below, as in a real terminal: a link, a command.
        self.may_wrap, self.wrapped = (), False
        self.decoder = codecs.getincrementaldecoder("utf-8")("replace")
        environment = {**os.environ, "TERM": "xterm-256color", "LC_ALL": "C.UTF-8", **(env or {})}
        environment = {name: value for name, value in environment.items() if value is not None}
        self.pid, self.fd = pty.fork()
        if self.pid == 0:
            # Tests that a shell started with "&" have these switched off, and those that
            # nohup started the last one, and so would everything below them. A real terminal
            # starts nothing like that.
            for name in (signal.SIGINT, signal.SIGQUIT, signal.SIGHUP):
                signal.signal(name, signal.SIG_DFL)
            # Ctrl+C throws away what the screen has not taken yet. In front of a person that is
            # nothing, but here the key can come in the middle of a picture.
            settings = termios.tcgetattr(0)
            settings[3] |= termios.NOFLSH
            termios.tcsetattr(0, termios.TCSANOW, settings)
            os.execvpe(command[0], command, environment)
        self.resize(cols, rows)

    def resize(self, cols, rows):
        """Also while the command runs. Until it draws everything again, a line that is
        too long now loses its end."""
        self.settling = self.pid and self.scrolled + [line for line in self.text().split("\n") if line]
        self.screen = [(line + [(" ", "")] * cols)[:cols] for line in self.screen]
        while len(self.screen) > rows:
            self.scrolled.append("".join(cell[0] for cell in self.screen.pop(0)).rstrip())
            self.y = max(0, self.y - 1)
        self.screen += [[(" ", "")] * cols for _ in range(rows - len(self.screen))]
        self.cols, self.rows, self.x = cols, rows, min(self.x, cols - 1)
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))

    def type(self, keys):
        os.write(self.fd, keys.encode())

    def text(self):
        return "\n".join("".join(cell[0] for cell in line).rstrip() for line in self.screen).rstrip()

    def everything(self):
        """What has scrolled away, too."""
        return "\n".join(self.scrolled + [self.text()])

    def wait(self, wanted, seconds=180):
        end = time.monotonic() + seconds
        while wanted not in self.text():
            if not self.read(end):
                raise AssertionError(f"{wanted!r} did not appear. The screen:\n{self.text()}")

    def finish(self, seconds=180):
        end = time.monotonic() + seconds
        while self.read(end):
            pass
        if self.status is None:
            raise AssertionError(f"still running after {seconds} s. The screen:\n{self.text()}")
        return self.status

    def read(self, end):
        """False when the command has ended or the time is over."""
        if self.status is not None:
            return False
        ready, _, _ = select.select([self.fd], [], [], max(0, end - time.monotonic()))
        if not ready:
            return False
        try:
            data = os.read(self.fd, 65536)
        except OSError:
            data = b""
        if not data:
            self.status = os.waitstatus_to_exitcode(os.waitpid(self.pid, 0)[1])
            return False
        self.show(self.decoder.decode(data))
        return True

    def show(self, text):
        self.raw += text
        text, self.pending = self.pending + text, ""
        at = 0
        while at < len(text):
            letter = text[at]
            if letter == "\x1b":
                match = SEQUENCE.match(text, at)
                if not match:
                    if len(text) - at < 12:
                        self.pending = text[at:]
                        return
                    raise AssertionError(f"unknown sequence {text[at:at + 12]!r}")
                self.sequence(*match.groups())
                at = match.end()
                continue
            at += 1
            if letter == "\n":
                self.wrapped = False
                self.next_line()
            elif letter == "\r":
                self.x = 0
            elif letter == "\b":
                self.x = max(0, self.x - 1)
            elif letter == "\x07":
                continue
            else:
                if self.x == self.cols:
                    self.show_line_end()
                self.screen[self.y][self.x] = (letter, self.style)
                self.x += 1

    def next_line(self):
        self.y += 1
        if self.y == self.rows:
            self.scrolled.append("".join(cell[0] for cell in self.screen[0]).rstrip())
            self.screen = self.screen[1:] + [[(" ", "")] * self.cols]
            self.y -= 1

    def show_line_end(self):
        if self.settling:
            self.x = self.cols - 1
            return
        line = "".join(cell[0] for cell in self.screen[self.y])
        if self.wrapped or any(part in line for part in self.may_wrap):
            self.wrapped = True
            self.next_line()
            self.x = 0
            return
        raise AssertionError(f"a line is wider than the {self.cols} columns:\n{self.text()}\nThe last that came: {self.raw[-400:]!r}")

    def sequence(self, private, numbers, kind):
        first = int(numbers.split(";")[0] or 0)
        empty = (" ", "")
        if private:
            assert numbers == "25" and kind in "hl", f"unknown sequence ?{numbers}{kind}"
            self.cursor = kind == "h"
        elif kind == "m":
            codes = [int(code or 0) for code in numbers.split(";")]
            self.style = "" if codes == [0] else f"{self.style};{numbers}".strip(";")
        elif kind == "A":
            assert self.y - max(first, 1) >= 0, "the cursor went above the screen"
            self.y -= max(first, 1)
        elif kind == "K":
            assert first == 0, "only K without a number is known"
            for x in range(self.x, self.cols):
                self.screen[self.y][x] = empty
        elif kind == "H":
            assert numbers == "", "only H without a number is known"
            self.x = self.y = 0
        elif kind == "J" and first == 2:
            self.settling = False
            self.screen = [[empty] * self.cols for _ in range(self.rows)]
        elif kind == "J":
            assert first == 0, "only J without a number and 2J are known"
            for x in range(self.x, self.cols):
                self.screen[self.y][x] = empty
            for y in range(self.y + 1, self.rows):
                self.screen[y] = [empty] * self.cols
        else:
            raise AssertionError(f"unknown sequence {numbers}{kind}")

    def html(self):
        """The screen as a page, to look at."""
        colours = {"31": "#f47067", "32": "#57ab5a", "33": "#c69026", "36": "#39c5cf"}
        lines = []
        for line in self.screen:
            parts = []
            for style, cells in itertools.groupby(line, key=lambda cell: cell[1]):
                codes = style.split(";")
                css = "".join(f"color:{colours[c]};" for c in codes if c in colours)
                css += "font-weight:700;" * ("1" in codes) + "opacity:.6;" * ("2" in codes)
                text = html.escape("".join(letter for letter, _ in cells))
                parts.append(f'<span style="{css}">{text}</span>' if css else text)
            lines.append("".join(parts).rstrip())
        body = "\n".join(lines).rstrip()
        return f'<pre style="font:15px/1.45 Cascadia Mono,Consolas,monospace;background:#0d1117;color:#e6edf3;padding:20px;margin:0">{body}</pre>'
