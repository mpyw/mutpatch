namespace Shop;

public static class Price
{
    /// <summary>Takes 10% off from 100 up.</summary>
    public static int Total(int n)
    {
        if (n >= 100)
        {
            return n * 9 / 10;
        }
        return n;
    }
}
