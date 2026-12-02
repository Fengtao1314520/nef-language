// An echo server on the local machine: it listens on a port, sends back the bytes it receives, and exits when the peer closes.
//
// Start it first, then connect a client from another terminal window or from your own code outside samples:
//
//	nf samples/echo.nf 9000
//
// The port comes from the command line (`args`); a fixed port would collide with another program on the same machine.
// Without threads it serves one connection at a time: accept, echo a few times, close, then exit.
// To serve continuously, put the accept-to-cleanup span inside a `while` loop.


let port:int = text.to_int(args[0])
let door:Listener = net.listen(port)
console.print("waiting on port:", port)

let one:Socket = door.accept()
console.print("connection accepted")

let box:Bytes = bytes.allocate(256)
let n:int = one.recv_into(box)
while (n > 0) {
    one.send(box.slice(0, n))
    n = one.recv_into(box)
}

one.close()
console.print("peer closed; shutting down")
