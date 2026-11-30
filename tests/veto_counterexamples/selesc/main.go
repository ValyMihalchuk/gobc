package main

func other(stop chan struct{}, cond bool) {
	if cond {
		close(stop) // a partner exists, but only on a path that is never taken
	}
}

func main() {
	ch := make(chan int)
	stop := make(chan struct{})
	go other(stop, false)
	select { // blocks forever: nobody sends on ch, stop is never closed
	case <-ch:
	case <-stop:
	}
}
