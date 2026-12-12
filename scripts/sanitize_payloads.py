#!/usr/bin/env python3
"""Convert local WAHA recordings to synthetic fixtures (Python 3.9+, stdlib)."""

import argparse
import fnmatch
import json
import os
from pathlib import Path
import shutil
import stat
import sys
import tempfile


# Only schema keys explicitly listed here survive. Engine-specific unknown keys
# may themselves contain personal data (e.g. maps indexed by JID or display name).
SCHEMA_KEYS = set("""
id timestamp event session engine me payload _data key message messages
from to participant author sender recipient chatId remoteJid fromMe hasMedia
body text caption name pushName pushname notifyName verifiedName displayName subject
phone number phoneNumber jid lid user server device status ack type source
media mimetype mimeType filename fileName url data base64 jpegThumbnail
thumbnail mediaKey directPath fileSha256 fileEncSha256 fileLength size
duration seconds width height latitude longitude location address description
contact contacts vcard vcards mentionedIds mentionedJid contextInfo quotedMsg
quotedMessage quotedMessageId stanzaId messageId messageTimestamp
replyTo ackName lastMessage
conversation extendedTextMessage imageMessage videoMessage audioMessage
documentMessage stickerMessage contactMessage contactsArrayMessage
locationMessage liveLocationMessage reactionMessage protocolMessage
ephemeralMessage viewOnceMessage viewOnceMessageV2 editedMessage
pollCreationMessage pollUpdateMessage options selectedOptions title
isGroup isStatus isForwarded forwardingScore broadcast starred
mediaUrl mediaData mediaType content contentType metadata environment
version engineVersion sessionName state error code reason retry
downloadUrl filehash thumbnailUrl profilePictureUrl picture about
""".split())
SAFE_STRINGS = {
    "event": set("""
        message message.any message.ack message.reaction message.revoked
        message.edited session.status engine.event presence.update
        poll.vote poll.vote.failed group.join group.leave
    """.split()),
    "engine": {"GOWS", "WEBJS", "NOWEB"},
    "status": {"STOPPED", "STARTING", "SCAN_QR_CODE", "WORKING", "FAILED"},
    "type": {"chat", "image", "video", "audio", "ptt", "document", "sticker"},
    "mimetype": {"image/jpeg", "image/png", "video/mp4", "audio/ogg", "application/pdf"},
}
SAFE_STRINGS["mimeType"] = SAFE_STRINGS["mimetype"]
MEDIA_KEYS = {"base64", "jpegThumbnail", "thumbnail", "mediaData"}


class Sanitizer:
    """Sequential aliases retain exact equality without publishing input hashes."""

    def __init__(self):
        self.aliases = {}

    def alias(self, value):
        if value not in self.aliases:
            self.aliases[value] = len(self.aliases) + 1
        return f"redacted-{self.aliases[value]:06d}"

    def clean(self, value, key=""):
        if isinstance(value, dict):
            # Sorted traversal makes aliases independent of JSON object ordering.
            return {
                k if k in SCHEMA_KEYS else self.alias(k): self.clean(value[k], k)
                for k in sorted(value)
            }
        if isinstance(value, list):
            return [self.clean(item, key) for item in value]
        if isinstance(value, str):
            if not value or value in SAFE_STRINGS.get(key, set()):
                return value
            if key in MEDIA_KEYS:
                return "Zml4dHVyZQ=="  # synthetic bytes: fixture
            return self.alias(value)
        if value is None or isinstance(value, bool):
            return value
        # Numbers may be phone numbers, coordinates, times or encoded media bytes.
        # Keep their JSON type, but no original numeric value.
        if isinstance(value, float):
            return 0.0
        if isinstance(value, int):
            return 0
        raise ValueError("unsupported JSON value")


def reject_constant(_):
    raise ValueError("non-standard JSON number")


def raise_scan_error(error):
    raise error


def recording_files(source, is_directory):
    if not is_directory:
        return [source]
    files = []
    # One exhaustive scan. os.walk otherwise suppresses scandir errors, which
    # could publish an incomplete batch when a nested directory is unreadable.
    for directory, dirs, names in os.walk(source, topdown=True, followlinks=False,
                                          onerror=raise_scan_error):
        directory_names = set(dirs)
        for name in dirs + names:
            path = Path(directory) / name
            mode = path.lstat().st_mode  # propagate access/stat errors on Python 3.9+
            if stat.S_ISLNK(mode):
                raise ValueError("input tree must not contain symlinks")
            if name in directory_names:
                if not stat.S_ISDIR(mode):
                    raise ValueError("input directory changed during scan")
            elif fnmatch.fnmatch(name, "*.json"):
                if not stat.S_ISREG(mode):
                    raise ValueError("input must contain regular JSON files")
                files.append(path)
    return sorted(files)


def convert(source, output):
    mode = source.lstat().st_mode
    is_directory = stat.S_ISDIR(mode)
    if not is_directory and not stat.S_ISREG(mode):
        raise ValueError("input must be a regular file or directory")
    source, output = source.resolve(), output.absolute()
    # Never overwrite raw data, reuse an output tree, or recursively ingest output.
    if output.exists() or output.is_symlink():
        raise ValueError("output must be a new directory")
    if is_directory and (output.resolve() == source or source in output.resolve().parents):
        raise ValueError("output must be outside input")
    files = recording_files(source, is_directory)
    if not files:
        raise ValueError("no JSON inputs")
    output.parent.mkdir(parents=True, exist_ok=True)
    staging = Path(tempfile.mkdtemp(prefix=".wsn-fixtures-", dir=output.parent))
    sanitizer = Sanitizer()
    try:
        for index, path in enumerate(files, 1):
            if not stat.S_ISREG(path.lstat().st_mode):
                raise ValueError("input must contain regular JSON files")
            with path.open(encoding="utf-8") as handle:
                raw = json.load(handle, parse_constant=reject_constant)
            if not isinstance(raw, dict):
                raise ValueError("each recording must be a JSON object")
            fixture = sanitizer.clean(raw)
            target = staging / f"fixture-{index:04d}.json"
            with target.open("x", encoding="utf-8") as handle:
                os.chmod(target, 0o600)
                json.dump(fixture, handle, ensure_ascii=True, indent=2, allow_nan=False)
                handle.write("\n")
        # mkdir reserves the destination exclusively, including against races.
        output.mkdir(mode=0o700)
        for path in staging.iterdir():
            path.rename(output / path.name)
    finally:
        shutil.rmtree(staging)
    return len(files)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("input", type=Path, help="recording JSON or directory (recursive)")
    parser.add_argument("output", type=Path, help="new directory, outside the input tree")
    args = parser.parse_args()
    try:
        count = convert(args.input, args.output)
    except (OSError, ValueError, RecursionError):
        # Exception messages and paths may include raw payload fragments or PII.
        print("Sanitization failed; check input JSON and use a new output directory.", file=sys.stderr)
        return 1
    print(f"Created {count} synthetic fixtures; review before publishing.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
