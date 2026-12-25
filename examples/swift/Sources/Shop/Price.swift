/// Takes 10% off from 100 up.
public func total(_ n: Int) -> Int {
    if n >= 100 {
        return n * 9 / 10
    }
    return n
}
