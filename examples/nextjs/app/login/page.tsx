import { TENANTS, USERS } from '@/lib/orderly/host';
import { signIn } from '../actions';

/** Pick a user. A real host has its own sign-in; KilasFlow never sees it. */
export default function LoginPage() {
	return (
		<main className="login">
			<div className="card">
				<h1>Sign in to Orderly</h1>
				<p className="muted">A pretend order-management SaaS with two customers. Each one is a KilasFlow tenant.</p>
				<form action={signIn}>
					{USERS.map((user) => (
						<button key={user.id} className="btn" type="submit" name="user" value={user.id} data-testid={`login-${user.id}`}>
							<span>
								<strong>{user.name}</strong> <span className="muted">· {TENANTS[user.tenant].name}</span>
							</span>
							<span className="pill">{user.role}</span>
						</button>
					))}
				</form>
			</div>
		</main>
	);
}
