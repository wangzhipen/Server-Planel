'use strict';

/** Canonical authenticated identity and explicit Host assignment service. */
function createUserAccessService({ users }) {
  if (!users) throw new Error('User repository is required');
  return {
    authenticate(username, password) { return users.authenticate(username, password); },
    changePassword(userId, currentPassword, newPassword) { return users.changePassword(userId, currentPassword, newPassword); },
    listUsers() { return users.list(); },
    createUser(input) { return users.create(input); },
    assignHosts(userId, hostIds) { return users.assignHosts(userId, hostIds); },
    hostIds(identity) { return identity?.role === 'admin' ? null : users.hostIds(identity?.id); },
    isAdmin(identity) { return identity?.role === 'admin'; },
  };
}

module.exports = { createUserAccessService };
