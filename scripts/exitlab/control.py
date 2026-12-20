from socket import *
import struct,threading,os
def answer(q,tcp):
    c=socket(AF_INET,SOCK_DGRAM)
    c.settimeout(2)
    c.sendto(q,("127.0.0.10",53))
    r=c.recv(2048)
    c.close()
    ed=q[10:12]==b'\0\1'
    tc=not tcp and os.path.exists('/tmp/tc')
    add=ed and (tc or os.path.exists('/tmp/opt'))
    if tc:
        r=r[:2]+b'\x83\x80'+r[4:6]+bytes(6)+q[12:q.index(b'\0',12)+5]
    if add and r[10:12]==bytes(2):
        r=r[:10]+b'\x00\x01'+r[12:]+bytes.fromhex("00002904d0000000000000")
    print("TCP" if tcp else "UDP",q[:2].hex(),"EDNS",ed,"OPT",add,"TC",tc,flush=True)
    return r
def session(c):
    with c, c.makefile('rb') as f:
        while True:
            n=f.read(2)
            if not n:return
            r=answer(f.read(int.from_bytes(n,'big')),True)
            c.sendall(struct.pack('!H',len(r))+r)
def udp():
    u=socket(AF_INET,SOCK_DGRAM)
    u.bind(('192.168.50.1',53))
    while True:
        q,a=u.recvfrom(2048)
        u.sendto(answer(q,False),a)
threading.Thread(target=udp,daemon=True).start()
l=socket()
l.bind(('192.168.50.1',53))
l.listen()
while True:
    threading.Thread(target=session,args=(l.accept()[0],),daemon=True).start()
