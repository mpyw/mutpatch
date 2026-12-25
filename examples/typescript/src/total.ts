// total takes 10% off from 100 up.
export function total(n: number): number {
  if (n >= 100) {
    return (n * 9) / 10;
  }
  return n;
}
