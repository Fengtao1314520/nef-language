// A mutable list shared across files
export shared bag:list<string> = []

export method size():int {
    return length(bag)
}
