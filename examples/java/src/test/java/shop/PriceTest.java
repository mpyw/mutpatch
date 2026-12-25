package shop;

import static org.junit.jupiter.api.Assertions.assertEquals;

import org.junit.jupiter.api.Test;

class PriceTest {
    @Test
    void takesTenPercentOffFrom100Up() {
        assertEquals(99, Price.total(99));
        assertEquals(90, Price.total(100));
    }
}
