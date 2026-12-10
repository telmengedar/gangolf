package main

import "context"

type historyCancelContext struct {
	context.Context
	cancel context.CancelFunc
	checks int
}

func (c *historyCancelContext) Err() error {
	c.checks++
	if c.checks == 3 {
		c.cancel()
	}
	return c.Context.Err()
}
