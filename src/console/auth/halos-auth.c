/* halos-auth: checks a user name and password for the console's lock (halos console --kiosk).
 * Run by root. Reads "<user>\0<password>\0" (at most 512 bytes) from standard input, asks PAM
 * (service halos-console: the system's own password rules, delay and lockout), then checks the
 * account is in the wheel group (the admins sudo allows). Prints nothing.
 * Exit 0: allowed; 1: wrong name or password; 2: right password but not an admin; 3: an error.
 * Built in Containerfile.helpers' console stage. */
#include <grp.h>
#include <pwd.h>
#include <security/pam_appl.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

static char buf[513];
static const char *password;

static int conv(int n, const struct pam_message **msg, struct pam_response **resp, void *data) {
	(void)data;
	if (n <= 0 || n > 8)
		return PAM_CONV_ERR;
	struct pam_response *r = calloc((size_t)n, sizeof *r);
	if (!r)
		return PAM_BUF_ERR;
	for (int i = 0; i < n; i++) {
		if (msg[i]->msg_style == PAM_PROMPT_ECHO_OFF) {
			r[i].resp = strdup(password);
			if (!r[i].resp) {
				for (int j = 0; j < i; j++)
					free(r[j].resp);
				free(r);
				return PAM_BUF_ERR;
			}
		}
		/* echo-on prompts (a second factor) get no answer: refused below */
		else if (msg[i]->msg_style == PAM_PROMPT_ECHO_ON) {
			for (int j = 0; j < i; j++)
				free(r[j].resp);
			free(r);
			return PAM_CONV_ERR;
		}
	}
	*resp = r;
	return PAM_SUCCESS;
}

static int in_wheel(const char *user) {
	struct passwd *pw = getpwnam(user);
	struct group *gr = getgrnam("wheel");
	if (!pw || !gr)
		return 0;
	if (pw->pw_gid == gr->gr_gid)
		return 1;
	for (char **m = gr->gr_mem; m && *m; m++)
		if (strcmp(*m, user) == 0)
			return 1;
	return 0;
}

int main(void) {
	size_t got = 0;
	ssize_t k;
	while (got < sizeof buf - 1 && (k = read(0, buf + got, sizeof buf - 1 - got)) > 0)
		got += (size_t)k;
	if (k < 0)
		return 3;
	const char *user = buf;
	size_t ul = strnlen(buf, got);
	if (ul == 0 || ul >= got || ul > 32)
		return 3;
	password = buf + ul + 1;
	if (strnlen(password, got - ul - 1) >= got - ul - 1)
		return 3; /* no closing NUL */
	/* the console's and halosd's rule: ^[a-z_][a-z0-9_-]{0,31}$ */
	if (!((user[0] >= 'a' && user[0] <= 'z') || user[0] == '_'))
		return 1;
	for (const char *c = user; *c; c++)
		if (!((*c >= 'a' && *c <= 'z') || (*c >= '0' && *c <= '9') || *c == '_' || *c == '-'))
			return 1;
	pam_handle_t *h = NULL;
	struct pam_conv pc = {conv, NULL};
	if (pam_start("halos-console", user, &pc, &h) != PAM_SUCCESS)
		return 3;
	pam_set_item(h, PAM_TTY, "tty1");
	int rc = pam_authenticate(h, PAM_DISALLOW_NULL_AUTHTOK);
	if (rc == PAM_SUCCESS)
		rc = pam_acct_mgmt(h, PAM_DISALLOW_NULL_AUTHTOK);
	pam_end(h, rc);
	explicit_bzero(buf + ul + 1, sizeof buf - ul - 1); /* the password; the name is still needed */
	if (rc != PAM_SUCCESS)
		return 1;
	return in_wheel(user) ? 0 : 2;
}
