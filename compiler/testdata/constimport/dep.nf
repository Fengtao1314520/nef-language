// Imported names must be recognized **inside function bodies** too: one `export const` and one `export shared`.
export const step:int = 7

export shared bag:list<int> = []

export method put(n:int) {
    bag.add(n)
}

export method count():int {
    return length(bag)
}
