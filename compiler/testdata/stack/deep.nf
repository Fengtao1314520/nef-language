// 200,000 levels of recursion, three slots per frame, called down to n=0 and back; the stack needed is far beyond the promised 8 MiB.
// Both paths (direct `nf file.nf` and a built executable) must yield the same "call nesting too deep, stack exhausted" message with exit code 1.
method walk(n:int, seen:int, depth:int):int {
    if (n == 0) {
        return seen + depth;
    }
    return walk(n - 1, seen + 1, depth + 1);
}
console.print(walk(200000, 0, 0))
