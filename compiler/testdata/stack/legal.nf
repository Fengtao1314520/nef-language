// The same function only recurses 5,000 levels: the guard must not touch it. Off-by-one in the stack base shows up as "ordinary recursion reports stack exhaustion".
method walk(n:int, seen:int, depth:int):int {
    if (n == 0) {
        return seen + depth;
    }
    return walk(n - 1, seen + 1, depth + 1);
}
console.print(walk(5000, 0, 0))
