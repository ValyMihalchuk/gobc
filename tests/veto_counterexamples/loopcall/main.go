package main

func send(ch chan int) { ch <- 1 }

func main() {
	ch := make(chan int, 1)
	for i := 0; i < 2; i++ {
		send(ch) // the loop is in the caller; the send site itself is not in a loop
	}
}
