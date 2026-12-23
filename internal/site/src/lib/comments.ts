/* Comments on nodes and interfaces (fork addition): one store for the whole app, kept
   current with PocketBase realtime. */
import { atom } from "nanostores"
import { pb } from "@/lib/api"

export interface CommentRecord {
	id: string
	key: string
	system: string
	text: string
	by: string
	updated: string
}

export const COMMENT_MAX = 160

/** comments by key: node|<mac> or if|<snmp device id>|<ifIndex> */
export const $comments = atom<Record<string, CommentRecord>>({})

export const nodeCommentKey = (mac: string) => `node|${mac.toLowerCase()}`
export const ifCommentKey = (device: string, ifIndex: number) => `if|${device}|${ifIndex}`

let started = false

/** loads the comments once and follows changes */
export function startComments() {
	if (started) return
	started = true
	pb.collection<CommentRecord>("comments")
		.getFullList({ fields: "id,key,system,text,by,updated", requestKey: "comments" })
		.then((list) => {
			const m: Record<string, CommentRecord> = {}
			for (const c of list) m[c.key] = c
			$comments.set(m)
		})
		.catch(() => {
			started = false
		})
	pb.collection<CommentRecord>("comments")
		.subscribe("*", (e) => {
			const m = { ...$comments.get() }
			if (e.action === "delete") delete m[e.record.key]
			else m[e.record.key] = e.record
			$comments.set(m)
		})
		.catch(() => {})
}

/** sets a comment's text; empty text deletes it */
export async function saveComment(key: string, system: string, text: string) {
	const cur = $comments.get()[key]
	const t = text.trim().slice(0, COMMENT_MAX)
	const m = { ...$comments.get() }
	if (!t) {
		if (cur) await pb.collection("comments").delete(cur.id)
		delete m[key]
	} else if (cur) {
		m[key] = await pb.collection<CommentRecord>("comments").update(cur.id, { text: t, by: pb.authStore.record?.email ?? "" })
	} else {
		m[key] = await pb
			.collection<CommentRecord>("comments")
			.create({ key, system, text: t, by: pb.authStore.record?.email ?? "" })
	}
	$comments.set(m)
}
