import { Plural, Trans, useLingui } from "@lingui/react/macro"
import { LoaderCircleIcon, PencilIcon, PlusIcon, Trash2Icon } from "lucide-react"
import { type FormEvent, useEffect, useState } from "react"
import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Separator } from "@/components/ui/separator"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { toast } from "@/components/ui/use-toast"
import { pb } from "@/lib/api"

/** User names and passwords for the cameras of the IOT app (fork addition). */

interface Login {
	id: string
	name: string
	api: "" | "isapi" | "dahua"
	username: string
	/** cameras it works on */
	used: number
}

const url = "/api/beszel/iot/logins"

export default function CameraLoginSettings() {
	const { t } = useLingui()
	const [list, setList] = useState<Login[] | null>(null)
	const [edit, setEdit] = useState<(Partial<Login> & { password: string }) | null>(null)
	const [remove, setRemove] = useState<Login | null>(null)
	const [saving, setSaving] = useState(false)

	const failed = (e: unknown) => toast({ title: t`Error`, description: (e as Error).message, variant: "destructive" })

	// biome-ignore lint/correctness/useExhaustiveDependencies: once
	useEffect(() => {
		pb.send<Login[]>(url, {})
			.then(setList)
			.catch((e) => !e?.isAbort && failed(e))
	}, [])

	const types = { any: t`All cameras`, isapi: "Hikvision (ISAPI)", dahua: "Dahua (CGI)" }

	async function save(e: FormEvent) {
		e.preventDefault()
		if (!edit) return
		setSaving(true)
		try {
			const { id, name, api, username, password } = edit
			setList(
				await pb.send<Login[]>(id ? `${url}/${id}` : url, {
					method: id ? "PUT" : "POST",
					body: { name: name ?? "", api: api ?? "", username: username ?? "", password },
				})
			)
			setEdit(null)
			toast({ title: t`Login saved`, description: t`The cameras that couldn't be read yet are tried with it now.` })
		} catch (x) {
			failed(x)
		} finally {
			setSaving(false)
		}
	}

	async function del() {
		if (!remove) return
		try {
			setList(await pb.send<Login[]>(`${url}/${remove.id}`, { method: "DELETE" }))
		} catch (x) {
			failed(x)
		}
		setRemove(null)
	}

	return (
		<div>
			<div className="flex flex-wrap items-end justify-between gap-3">
				<div className="max-w-2xl">
					<h3 className="text-xl font-medium mb-2">
						<Trans>Camera logins</Trans>
					</h3>
					<p className="text-sm text-muted-foreground leading-relaxed">
						<Trans>
							The IOT app reads the cameras with these. Each camera remembers which one works. A login that a camera refuses
							is tried on it once an hour at most, so that the camera doesn't lock the account.
						</Trans>
					</p>
				</div>
				<Button onClick={() => setEdit({ username: "admin", password: "" })}>
					<PlusIcon className="size-4 me-1.5" />
					<Trans>Add login</Trans>
				</Button>
			</div>
			<Separator className="my-4" />
			{!list ? (
				<LoaderCircleIcon className="animate-spin size-6 opacity-60" />
			) : list.length === 0 ? (
				<p className="text-sm text-muted-foreground py-6 text-center">
					<Trans>No logins yet.</Trans>
				</p>
			) : (
				<div className="rounded-md border overflow-x-auto">
					<Table>
						<TableHeader>
							<TableRow>
								<TableHead className="px-4">
									<Trans>Name</Trans>
								</TableHead>
								<TableHead className="px-4">
									<Trans>User name</Trans>
								</TableHead>
								<TableHead className="px-4">
									<Trans>For</Trans>
								</TableHead>
								<TableHead className="px-4">
									<Trans>Works on</Trans>
								</TableHead>
								<TableHead className="w-0" />
							</TableRow>
						</TableHeader>
						<TableBody>
							{list.map((l) => (
								<TableRow key={l.id}>
									<TableCell className="px-4 py-2">{l.name || l.username}</TableCell>
									<TableCell className="px-4 py-2">{l.username}</TableCell>
									<TableCell className="px-4 py-2">{types[l.api || "any"]}</TableCell>
									<TableCell className="px-4 py-2 tabular-nums">
										<Plural value={l.used} one="# camera" other="# cameras" />
									</TableCell>
									<TableCell className="px-2 py-1 whitespace-nowrap">
										<Button variant="ghost" size="icon" aria-label={t`Edit`} onClick={() => setEdit({ ...l, password: "" })}>
											<PencilIcon className="size-4" />
										</Button>
										<Button variant="ghost" size="icon" aria-label={t`Delete`} onClick={() => setRemove(l)}>
											<Trash2Icon className="size-4" />
										</Button>
									</TableCell>
								</TableRow>
							))}
						</TableBody>
					</Table>
				</div>
			)}
			<p className="text-xs text-muted-foreground mt-3 leading-relaxed">
				<Trans>
					Passwords are kept in the hub's database, like the SNMP ones, so also in its backups. They go to the agents that read
					the cameras, and are never shown again.
				</Trans>
			</p>

			<Dialog open={!!edit} onOpenChange={(o) => !o && setEdit(null)}>
				<DialogContent className="sm:max-w-md">
					<DialogHeader>
						<DialogTitle>{edit?.id ? <Trans>Edit login</Trans> : <Trans>Add login</Trans>}</DialogTitle>
					</DialogHeader>
					{edit && (
						<form onSubmit={save} className="grid gap-4" autoComplete="off">
							<div className="grid gap-1.5">
								<Label htmlFor="cam-name">
									<Trans>Name (optional)</Trans>
								</Label>
								<Input
									id="cam-name"
									maxLength={100}
									value={edit.name ?? ""}
									onChange={(e) => setEdit({ ...edit, name: e.target.value })}
								/>
							</div>
							<div className="grid gap-1.5">
								<Label htmlFor="cam-api">
									<Trans>For</Trans>
								</Label>
								<Select
									value={edit.api || "any"}
									onValueChange={(v) => setEdit({ ...edit, api: v === "any" ? "" : (v as Login["api"]) })}
								>
									<SelectTrigger id="cam-api">
										<SelectValue />
									</SelectTrigger>
									<SelectContent>
										{Object.entries(types).map(([k, label]) => (
											<SelectItem key={k} value={k}>
												{label}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
							</div>
							<div className="grid gap-1.5">
								<Label htmlFor="cam-user">
									<Trans>User name</Trans>
								</Label>
								<Input
									id="cam-user"
									required
									maxLength={200}
									autoComplete="off"
									value={edit.username ?? ""}
									onChange={(e) => setEdit({ ...edit, username: e.target.value })}
								/>
							</div>
							<div className="grid gap-1.5">
								<Label htmlFor="cam-pass">
									<Trans>Password</Trans>
								</Label>
								<Input
									id="cam-pass"
									type="password"
									required={!edit.id}
									maxLength={500}
									autoComplete="new-password"
									placeholder={edit.id ? t`Leave empty to keep it` : ""}
									value={edit.password}
									onChange={(e) => setEdit({ ...edit, password: e.target.value })}
								/>
							</div>
							<DialogFooter>
								<Button type="submit" disabled={saving}>
									{saving && <LoaderCircleIcon className="size-4 me-1.5 animate-spin" />}
									<Trans>Save</Trans>
								</Button>
							</DialogFooter>
						</form>
					)}
				</DialogContent>
			</Dialog>

			<AlertDialog open={!!remove} onOpenChange={(o) => !o && setRemove(null)}>
				<AlertDialogContent>
					<AlertDialogHeader>
						<AlertDialogTitle>
							<Trans>Delete the login {remove?.name || remove?.username}?</Trans>
						</AlertDialogTitle>
						<AlertDialogDescription>
							<Trans>The cameras it works on can't be read any more, unless another login works on them.</Trans>
						</AlertDialogDescription>
					</AlertDialogHeader>
					<AlertDialogFooter>
						<AlertDialogCancel>
							<Trans>Cancel</Trans>
						</AlertDialogCancel>
						<AlertDialogAction onClick={del}>
							<Trans>Delete</Trans>
						</AlertDialogAction>
					</AlertDialogFooter>
				</AlertDialogContent>
			</AlertDialog>
		</div>
	)
}
