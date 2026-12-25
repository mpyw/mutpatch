use shop::total;

#[test]
fn takes_ten_percent_off_from_100_up() {
    assert_eq!(total(99), 99);
    assert_eq!(total(100), 90);
}
