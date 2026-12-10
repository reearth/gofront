package main

// GreetService is bound to the page: frontend/bindings has its methods.
type GreetService struct{}

// Greet returns a greeting for name.
func (g *GreetService) Greet(name string) string {
	return "Hello, " + name + "!"
}
