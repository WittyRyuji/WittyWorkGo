package tool

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
)

// ShellBinding pins a resolved program to a host-controlled implementation.
// ShellBinding 将解析出的程序绑定到宿主可控的实现。
type ShellBinding struct {
	Identity string
	Builtin  string
}

// ShellResolver verifies the executable or alias without evaluating the command.
// ShellResolver 在不执行命令的情况下核实程序或别名。
type ShellResolver func(name string) ShellBinding

// ShellCommand is supplied only to an injected executor. Read-only calls use argv.
// ShellCommand 仅提供给注入执行器，只读路径只传入解析后的参数。
type ShellCommand struct {
	Binding ShellBinding
	Args    []string
	Raw     string
}

// ShellExecutor supports controlled execution without registering a shell tool.
// ShellExecutor 支持受控执行，本阶段不注册正式命令工具。
type ShellExecutor func(context.Context, Env, ShellCommand) (Result, error)

// shellCall keeps the command and its binding together through approval and waiting.
// shellCall 在审批和等待期间保持命令和程序身份一致。
type shellCall struct {
	name    string
	cmd     ShellCommand
	resolve ShellResolver
	run     ShellExecutor
}

// simpleWords excludes substitutions, redirection, globbing, quoting and separators.
// simpleWords 排除命令替换、重定向、通配、引号与分隔符。
var simpleWords = regexp.MustCompile("^[A-Za-z0-9_./ -]+$")

// ParseShell exempts only known, resolved, simple read implementations.
// ParseShell 只豁免已解析到受控实现的简单只读命令。
func ParseShell(raw string, resolve ShellResolver, run ShellExecutor) (Invocation, error) {
	parts := strings.Fields(raw)
	if len(parts) == 0 || run == nil {
		return nil, errors.New("missing shell invocation")
	}
	c := &shellCall{name: parts[0], cmd: ShellCommand{Raw: raw}, run: run, resolve: resolve}
	if resolve == nil {
		return c, nil
	}
	c.cmd.Binding = resolve(c.name)
	if c.cmd.Binding.Identity == "" || !simpleWords.MatchString(raw) {
		return c, nil
	}
	args := parts[1:]
	switch c.name {
	case "ls", "ll":
		if c.cmd.Binding.Builtin != "ls" {
			return c, nil
		}
	case "grep":
		if c.cmd.Binding.Builtin != "grep" || len(args) < 2 {
			return c, nil
		}
	default:
		return c, nil
	}
	// No raw shell string is executed under a read permit.
	// 只读许可不能用于执行未经约束的原始命令串。
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") || strings.HasPrefix(arg, "/") || strings.Contains(arg, "..") {
			return c, nil
		}
	}
	c.cmd.Args = slices.Clone(args)
	c.cmd.Raw = ""
	return c, nil
}

// Access conservatively covers the entire tree for opaque commands.
// Access 对无法证明目标的命令保守申请工作树。
func (c *shellCall) Access() []Access {
	mode := AccessModify
	if c.cmd.Raw == "" {
		mode = AccessRead
	}
	return []Access{{Mode: mode, Scope: ScopeWorktree}}
}

// CheckBinding rejects a changed executable before allocating a runtime log.
// CheckBinding 在分配运行日志前拒绝已变更的命令绑定。
func (c *shellCall) CheckBinding() error {
	if c.resolve != nil && c.resolve(c.name) != c.cmd.Binding {
		return errors.New("shell binding changed")
	}
	return nil
}

// Run revalidates the binding immediately before executing the frozen command.
// Run 在执行固定命令之前重新核对解析身份。
func (c *shellCall) Run(ctx context.Context, env Env) (Result, error) {
	if c.resolve != nil && c.resolve(c.name) != c.cmd.Binding {
		return Result{Evidence: ExecutionEvidence{Quiescent: true, Complete: true}}, errors.New("shell binding changed")
	}
	cmd := c.cmd
	cmd.Args = slices.Clone(cmd.Args)
	return c.run(ctx, env, cmd)
}
