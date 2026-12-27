"""Read ARCX v102 members and the game tables stored in them."""

import hashlib
import struct

import lz4.block
import xxhash
import xxtea

# Read-only ARCX framing from tools/jp-loc/stella_loc/arcx.py.
HEADER = struct.Struct("<4s5I")
ENTRY = struct.Struct("<QIII")
MASK = b"&^^%#$#_$!@![]<_>?GHBFR_7481SDR_"
KEY = hashlib.md5(struct.pack("<I", 65025)).digest()
TABLE_MAGIC = 0x00039354


class Archive:
    def __init__(self, path):
        self.path = path
        self.data = path.read_bytes()
        if len(self.data) < HEADER.size:
            raise ValueError(f"{path}: truncated ARCX header")
        magic, version, flags, original, stored, count = HEADER.unpack_from(self.data)
        if (magic, version, flags) != (b"\x1aBAR", 102, 0x111) or original != ENTRY.size * count:
            raise ValueError(f"{path}: unsupported ARCX header")
        masked = self.data[HEADER.size : HEADER.size + stored]
        if len(masked) != stored:
            raise ValueError(f"{path}: truncated ARCX directory")
        toc = bytes(byte ^ MASK[index % len(MASK)] for index, byte in enumerate(masked))
        try:
            toc = lz4.block.decompress(toc, original)
        except lz4.block.LZ4BlockError as error:
            raise ValueError(f"{path}: invalid compressed ARCX directory: {error}") from None
        if len(toc) != original:
            raise ValueError(f"{path}: invalid decompressed ARCX directory size")
        self.entries = {key: (offset, size, packed) for key, offset, size, packed in ENTRY.iter_unpack(toc)}
        if len(self.entries) != count:
            raise ValueError(f"{path}: duplicate ARCX entry IDs")

    @staticmethod
    def member_id(name):
        return xxhash.xxh64_intdigest(name.replace("\\", "/").lower().encode("utf-8"))

    def __contains__(self, name):
        return self.member_id(name) in self.entries

    def member(self, name):
        try:
            offset, size, packed = self.entries[self.member_id(name)]
        except KeyError:
            raise ValueError(f"{self.path}: missing member {name}") from None
        compressed = self.data[offset : offset + packed]
        if len(compressed) != packed:
            raise ValueError(f"{self.path}: truncated ARCX member {name}")
        try:
            encrypted = lz4.block.decompress(compressed, size)
        except lz4.block.LZ4BlockError as error:
            raise ValueError(f"{self.path}: invalid compressed ARCX member {name}: {error}") from None
        return xxtea.decrypt(encrypted, KEY, padding=xxtea.Padding.LENGTH_WORD_SUFFIX)


class BinaryReader:
    def __init__(self, data):
        self.data = data
        self.position = 0

    def take(self, size):
        end = self.position + size
        if end > len(self.data):
            raise ValueError("truncated binary data")
        value = self.data[self.position : end]
        self.position = end
        return value

    def integer(self, size):
        return int.from_bytes(self.take(size), "little")

    def varint(self):
        value = 0
        for shift in range(0, 64, 7):
            byte = self.integer(1)
            if shift == 63 and byte > 1:
                raise ValueError("protobuf varint exceeds 64 bits")
            value |= (byte & 0x7F) << shift
            if byte < 0x80:
                return value
        raise ValueError("unterminated protobuf varint")

    def at_end(self):
        return self.position == len(self.data)


def decode_row(data, names, repeated=()):
    reader = BinaryReader(data)
    row = {}
    while not reader.at_end():
        number, wire = divmod(reader.varint(), 8)
        if number == 0:
            raise ValueError("invalid protobuf field number 0")
        if wire == 0:
            value = reader.varint()
        elif wire == 2:
            value = reader.take(reader.varint())
        elif wire in (1, 5):
            reader.take(8 if wire == 1 else 4)
            if number in names:
                raise ValueError(f"unexpected fixed-width field for {names[number]}")
            continue
        else:
            raise ValueError(f"unsupported protobuf wire type {wire}")
        if number in names:
            name = names[number]
            decoded = value.decode("utf-8") if wire == 2 else value
            if name in repeated:
                row.setdefault(name, []).append(decoded)
            else:
                row[name] = decoded
    return row


def read_table(archive, table, *, repeated=(), **fields):
    member = f"bin/{table}.bytes"
    reader = BinaryReader(archive.member(member))
    names = {number: name for name, number in fields.items()}
    try:
        if reader.integer(4) != TABLE_MAGIC:
            raise ValueError("invalid table magic")
        reader.take(reader.integer(2))  # Table version string.
        has_key = reader.integer(1)
        key_kind = reader.integer(1)
        if has_key not in (0, 1) or (has_key and key_kind not in (0, 1, 2)):
            raise ValueError(f"invalid table key format {has_key}/{key_kind}")
        rows = []
        for _ in range(reader.integer(4)):
            if has_key:
                key_size = reader.integer(2) if key_kind == 0 else (4 if key_kind == 1 else 8)
                reader.take(key_size)
            rows.append(decode_row(reader.take(reader.integer(2)), names, repeated))
        if not reader.at_end():
            raise ValueError("extra data after final row")
    except ValueError as error:
        raise ValueError(f"{archive.path}:{member}: {error}") from error
    return rows
