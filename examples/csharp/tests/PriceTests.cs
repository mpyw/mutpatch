using Shop;
using Xunit;

public class PriceTests
{
    [Fact]
    public void TakesTenPercentOffFrom100Up()
    {
        Assert.Equal(99, Price.Total(99));
        Assert.Equal(90, Price.Total(100));
    }
}
