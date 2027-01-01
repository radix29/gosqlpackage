// Package module reads the head of a view, procedure, function, trigger, rule or default: all of
// its CREATE statement that comes before the body. A package keeps the head apart from
// the body, and the catalog does not have everything that is in it: the defaults of
// the parameters and the expressions of a returned table's computed columns are in the
// text only.
//
// It is no T-SQL parser. It knows the grammar of heads, refuses what it does not know,
// and reads nothing of the body but its end; Names lists the names in a body, without
// what they mean. It needs no server.
package module
