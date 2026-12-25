Launch a sub-agent to perform a task in parallel. The sub-agent gets its own session and context window, preventing it from consuming your main conversation's tokens.

**Agent types:**
- `task` (default): Read-only search agent with glob, grep, ls, view tools. Best for finding code, searching files, and gathering context.
- `coder`: Full coding agent with edit, write, bash, and all other tools. Use when you need a sub-agent to make changes independently.
- `plan`: Analysis-only agent that prepares implementation plans without modifying files.

**When to use:**
- Searching for something across many files where you're not confident on the first try
- Running independent research tasks in parallel
- Delegating a well-defined subtask without polluting your main context
- Having multiple agents explore different approaches simultaneously

**Parameters:**
- `prompt` (required): The task description for the sub-agent
- `agent_type` (optional): Which agent configuration to use ("task", "coder", or "plan")

The sub-agent's output is returned as text. It cannot see your conversation history — provide all necessary context in the prompt.