package server

import "github.com/sirin-interact/worky/daemon/internal/protocol"

// accountWork returns the work of a request about the accounts, or nil when it
// is about something else.
func (c *conn) accountWork(req protocol.Request) work {
	accounts := c.srv.Accounts
	if accounts == nil {
		return nil
	}
	switch req.Method {
	case protocol.MethodAccountList:
		return answer(req, func(p protocol.AccountListParams) (protocol.AccountListResult, *protocol.Error) {
			return accounts.List(p), nil
		})
	case protocol.MethodAccountAdd:
		return answer(req, func(p protocol.AccountAddParams) (protocol.AccountResult, *protocol.Error) {
			added, perr := accounts.Add(p)
			return protocol.AccountResult{Account: added}, perr
		})
	case protocol.MethodAccountRename:
		return do(req, accounts.Rename)
	case protocol.MethodAccountRemove:
		return do(req, accounts.Remove)
	case protocol.MethodAccountSetDefault:
		return do(req, func(p protocol.AccountSetDefaultParams) *protocol.Error {
			return accounts.SetDefault(p, c.srv.Projects.Has)
		})
	case protocol.MethodAccountUsage:
		return answer(req, func(p protocol.AccountIDParams) (protocol.AccountUsage, *protocol.Error) {
			return accounts.Usage(c.ctx, p.AccountID)
		})
	case protocol.MethodSessionMove:
		// Like closing a session, it lets the program finish.
		return c.touches(answer(req, func(p protocol.SessionMoveParams) (protocol.SessionResult, *protocol.Error) {
			moved, perr := c.srv.Sessions.Move(p)
			if perr != nil {
				return protocol.SessionResult{}, perr
			}
			return protocol.SessionResult{Session: moved.Info()}, nil
		}))
	}
	return nil
}
