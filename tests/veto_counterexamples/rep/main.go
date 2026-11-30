package main

func send(ch chan int) { ch <- 1 }

func main() {
	ch := make(chan int, 1)
	send(ch)
	send(ch) // blocks forever: second send into a full cap-1 buffer
}
