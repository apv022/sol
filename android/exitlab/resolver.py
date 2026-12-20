"""Disposable emulator DNS. Bind loopback only, answer lab.test, never recurse."""
import socket
import struct

sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
sock.bind(("127.0.0.1", 53))
while True:
    data, peer = sock.recvfrom(4096)
    if len(data) < 17:
        continue
    end = data.find(b"\0", 12)
    if end < 12 or end + 5 > len(data):
        continue
    question = data[12:end+5]
    kind = int.from_bytes(question[-4:-2], "big")
    if question[:-4].lower().endswith(b"\x03sol\0"):
        print("FAIL private query", flush=True)
    answer = b""
    if question[:-4].lower() == b"\x03lab\x04test\0" and kind in (1, 28):
        addr = socket.inet_pton(socket.AF_INET, "192.0.2.7") if kind == 1 else socket.inet_pton(socket.AF_INET6, "2001:db8::7")
        answer = b"\xc0\x0c" + question[-4:] + struct.pack("!IH", 0, len(addr)) + addr
        print("query", kind, flush=True)
    header = struct.pack("!HHHHH", 0x8180 if answer else 0x8183, 1, int(bool(answer)), 0, 0)
    sock.sendto(data[:2] + header + question + answer, peer)
