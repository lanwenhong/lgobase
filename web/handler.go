package web

// HandlerFunc handles one stage of an HTTP request.
type HandlerFunc func(*Context)

const abortIndex = int(^uint(0) >> 1)
