package cmd

import "github.com/alecthomas/kong"

func commandFlag(node *kong.Node, name string) (*kong.Node, *kong.Flag) {
	if node == nil {
		return nil, nil
	}
	if owner, flag := commandFlag(node.Parent, name); flag != nil {
		return owner, flag
	}
	for _, flag := range node.Flags {
		if name == "--"+flag.Name || flag.Short != 0 && name == "-"+string(flag.Short) {
			return node, flag
		}
		for _, alias := range flag.Aliases {
			if name == "--"+alias || len(alias) == 1 && name == "-"+alias {
				return node, flag
			}
		}
	}
	return nil, nil
}

func commandChild(node *kong.Node, name string) *kong.Node {
	if node == nil {
		return nil
	}
	for _, child := range node.Children {
		if child.Type == kong.CommandNode && child.Name == name {
			return child
		}
	}
	for _, child := range node.Children {
		if child.Type != kong.CommandNode {
			continue
		}
		for _, alias := range child.Aliases {
			if alias == name {
				return child
			}
		}
	}
	return nil
}
