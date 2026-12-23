import { DatabaseSync } from 'node:sqlite';
import { join } from 'node:path';

/**
 * Makes the data directory of a stopped instance the one of a server that ran
 * without a sign-in before owner accounts existed. The migration finds that out
 * from what is in an older database (internal/database proves it); here the
 * database is a new one, so its answer is written in its place.
 */
export function usedWithoutSignIn(dataDir: string): void {
	const database = new DatabaseSync(join(dataDir, 'kilasflow.db'));
	try {
		database.exec("UPDATE installations SET sign_in = 'open'");
	} finally {
		database.close();
	}
}
