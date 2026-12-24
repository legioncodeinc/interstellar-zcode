package auth

func (c AuthenticatedContext) RequireWorkspace(workspaceKey string) error {
	if workspaceKey == "" || workspaceKey != c.WorkspaceKey {
		return reject(CodeWorkspaceScopeRejected, "workspace is outside authenticated scope")
	}
	return nil
}

func (c AuthenticatedContext) AuthorizeMailbox(workspaceKey string, recipientRole Role, recipientSessionID string) error {
	if workspaceKey == "" || workspaceKey != c.WorkspaceKey {
		return reject(CodeMailboxConsumerRejected, "mailbox workspace is outside authenticated scope")
	}
	roleMatches := recipientRole != "" && recipientRole == c.Role
	sessionMatches := recipientSessionID != "" && recipientSessionID == c.SessionID
	if !roleMatches && !sessionMatches {
		return reject(CodeMailboxConsumerRejected, "authenticated principal is not the mailbox recipient")
	}
	return nil
}
