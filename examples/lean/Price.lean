/-- Takes 10% off from 100 up. -/
def total (n : Nat) : Nat :=
  if n ≥ 100 then n * 9 / 10 else n
