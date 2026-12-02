// The top-level slot is a **static slot**: when a function in this file is called from another file's top level, this file's top level has long finished,
// and that slot must still be readable. So its destruction point is at program end, not here.
let names:list<string> = ["甲", "乙", "丙"]

export method count():int {
    return length(names)
}

export method line():string {
    let out:string = ""
    for (s:string in names) {
        out = out + s
    }
    return out
}
