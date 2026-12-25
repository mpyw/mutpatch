import Testing

import Shop

@Suite struct PriceTests {
    @Test func takesTenPercentOffFrom100Up() {
        #expect(total(99) == 99)
        #expect(total(100) == 90)
    }
}
