package shop;

public final class Price {
    private Price() {}

    /** Takes 10% off from 100 up. */
    public static int total(int n) {
        if (n >= 100) {
            return n * 9 / 10;
        }
        return n;
    }
}
