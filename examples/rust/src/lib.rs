/// Takes 10% off from 100 up.
pub fn total(n: u32) -> u32 {
    if n >= 100 {
        return n * 9 / 10;
    }
    n
}
