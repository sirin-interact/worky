package server

import "github.com/sirin-interact/worky/daemon/internal/protocol"

// teamWork returns the work of a request about the teams, or nil when it is
// about something else.
func (c *conn) teamWork(req protocol.Request) work {
	teams := c.srv.Teams
	if teams == nil {
		return nil
	}
	switch req.Method {
	case protocol.MethodTeamList:
		return answer(req, func(p protocol.TeamListParams) (protocol.TeamListResult, *protocol.Error) {
			return teams.List(p), nil
		})
	case protocol.MethodTeamGet:
		return answer(req, teams.Get)
	case protocol.MethodTeamCreate:
		return answer(req, teams.Create)
	case protocol.MethodTeamInvite:
		return answer(req, teams.Invite)
	case protocol.MethodTeamJoin:
		return answer(req, teams.Join)
	case protocol.MethodTeamLeave:
		return do(req, teams.Leave)
	case protocol.MethodTeamRemoveMember:
		return do(req, teams.RemoveMember)
	case protocol.MethodTeamLink:
		return do(req, teams.Link)
	case protocol.MethodTeamDo:
		return answer(req, teams.Do)
	case protocol.MethodTeamDiscard:
		return do(req, teams.Discard)
	case protocol.MethodTeamHost:
		return answer(req, teams.Host)
	}
	return nil
}
