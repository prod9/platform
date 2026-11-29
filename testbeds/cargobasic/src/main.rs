fn greeting() -> &'static str {
    "hello from cargobasic"
}

fn main() {
    println!("{}", greeting());
}

#[cfg(test)]
mod tests {
    #[test]
    fn greets() {
        assert_eq!(super::greeting(), "hello from cargobasic");
    }
}
