-- Password sign-in was removed in favour of Google; the stored hashes are dead weight.
UPDATE users SET password_hash = '';
