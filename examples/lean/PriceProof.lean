import Price

theorem total_of_ge (n : Nat) (h : n ≥ 100) : total n = n * 9 / 10 := by
  simp [total, h]

theorem total_of_lt (n : Nat) (h : n < 100) : total n = n := by
  simp [total, Nat.not_le.mpr h]
