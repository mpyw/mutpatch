import kotlin.test.Test
import kotlin.test.assertEquals

class PriceTest {
    @Test
    fun takesTenPercentOffFrom100Up() {
        assertEquals(99, total(99))
        assertEquals(90, total(100))
    }
}
