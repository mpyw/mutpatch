/** Takes 10% off from 100 up. */
fun total(n: Int): Int {
    if (n >= 100) {
        return n * 9 / 10
    }
    return n
}
