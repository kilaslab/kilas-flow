/**
 * What the n8n import says about a workflow, in Indonesian (F21 of the UI sweep).
 *
 * The import report is the importer's own English, several hundred sentences of
 * it. These are the ones people meet: counted over n8n's public templates, they
 * are about 19 of every 20 lines a report holds. Any other is shown as the
 * importer wrote it, which is worth more than a translation that says less.
 *
 * Kept out of the message files and loaded only by an editor in Indonesian,
 * since it is long and no other page has a use for it. English is the key, and
 * in the translation `{1}` is the first part of the sentence as it was written.
 * `{1!}` is a part that is a sentence of this table too, `{1;}` several of them
 * with a semicolon between, and `{1|}` with "or" between: where one of those is
 * not known, the whole sentence stays in English and not half of it.
 * import-reasons.test.ts holds the English to the Go sources.
 */
export const IMPORT_REASONS: readonly [english: string, indonesian: string][] = [
	// Credentials.
	[
		'this node used {*} in n8n. Credential identifiers belong to the instance they came from, so the node was imported unbound: {*} before activating.',
		'Di n8n node ini memakai {1}. Isi credential tidak ikut di file n8n, jadi node ini belum punya credential. Sebelum otomasi diaktifkan: {2;}.'
	],
	['create {*} and attach it', 'buat {1|}, lalu pasang di node ini'],
	['a KilasFlow {q} credential (type {*})', 'credential KilasFlow "{1}" (tipe {2})'],
	['a {*} credential', 'credential {1}'],
	['KilasFlow has no {*} credential type, so attach a local credential the node accepts', 'pasang credential lain yang diterima node ini, karena KilasFlow tidak punya tipe credential {1}'],
	[
		'this node listed {*} in n8n, which its authentication setting does not read (n8n keeps a credential chosen under an earlier setting); {*}.',
		'Di n8n node ini masih menyimpan {1}, padahal pengaturan autentikasinya tidak memakai itu. Sisa itu tidak ikut diimpor, dan tidak ada yang perlu dipasang.'
	],
	[
		"this HTTP Request authenticated with n8n's {*} credential. Credentials are not imported: create {*} and attach it before running the workflow.",
		'HTTP Request ini masuk dengan credential {1} di n8n. Credential tidak ikut diimpor: buat {2|}, lalu pasang sebelum otomasi dijalankan.'
	],
	[
		"this HTTP Request signed its request with n8n's {*} credential. Credentials are not imported: create {*} and attach it before running the workflow.",
		'HTTP Request ini mengirim request dengan credential {1} di n8n. Credential tidak ikut diimpor: buat {2|}, lalu pasang sebelum otomasi dijalankan.'
	],
	[
		"this HTTP Request signed its request with n8n's {*} credential, which KilasFlow has no credential type for; switch to generic authentication with one of {*} that carries the same secret",
		'HTTP Request ini memakai credential {1} di n8n, dan KilasFlow tidak punya tipe itu. Ganti ke autentikasi generic dengan salah satu dari {2} yang berisi kunci yang sama.'
	],
	['attach a local {*} credential holding the same secret n8n kept in {*}', 'Pasang credential {1} di sini, dengan kunci yang sama seperti {2} di n8n.'],
	[
		"attach a linkedInOAuth2Api credential and paste into it a LinkedIn member access token granted {*}; LinkedIn's member tokens expire after about 60 days and must then be pasted again, as there is no Connect button for LinkedIn yet",
		'Pasang credential linkedInOAuth2Api, lalu tempel access token member LinkedIn dengan izin {1}. Token LinkedIn berlaku sekitar 60 hari dan harus ditempel lagi setelah itu, karena tombol Connect untuk LinkedIn belum ada.'
	],
	['this Webhook used n8n header auth. Attach a KilasFlow httpHeaderAuth credential before activating the workflow.', 'Webhook ini memakai header auth di n8n. Pasang credential httpHeaderAuth KilasFlow sebelum otomasi diaktifkan.'],
	['this form used n8n {*} auth. Attach the matching KilasFlow credential before activating the workflow.', 'Form ini memakai auth {1} di n8n. Pasang credential KilasFlow yang sama jenisnya sebelum otomasi diaktifkan.'],
	[
		'the n8nApi credential is not carried and none is needed: the node now acts on this workspace, the one the workflow is imported into, rather than on the n8n instance the credential pointed at',
		'Credential n8nApi tidak ikut diimpor dan tidak dibutuhkan: node ini sekarang bekerja di ruang kerja ini, bukan di n8n yang dulu.'
	],
	[
		"n8n keeps the Gemini key in a googlePalmApi credential; here the same key is a googleGeminiApi credential. The base URL was set to Gemini's OpenAI-compatible API, https://generativelanguage.googleapis.com/v1beta/openai.",
		'n8n menyimpan kunci Gemini di credential googlePalmApi. Di sini kunci yang sama masuk ke credential googleGeminiApi. Base URL sudah diisi dengan API Gemini yang kompatibel dengan OpenAI.'
	],
	[
		"n8n's Slack OAuth2 credential acted as the person who connected it; this server's Slack OAuth2 credential acts as the app's bot, so what this node sends shows the bot as its author and it reads only the channels the bot is in. Invite the bot to those channels before activating.",
		'Di n8n credential Slack OAuth2 bertindak sebagai orang yang menyambungkannya. Di sini ia bertindak sebagai bot aplikasinya: pesan tampil dari bot, dan hanya channel yang diikuti bot yang bisa dibaca. Undang bot ke channel-channel itu sebelum otomasi diaktifkan.'
	],
	// Nodes that did not import, and steps left out.
	['{*} It was imported as an unsupported placeholder: the workflow can be edited, but it cannot run until this node is replaced.', '{1!} Tempatnya diisi node pengganti sementara: otomasi bisa diedit, tapi belum bisa dijalankan sampai node ini diganti.'],
	['{*} It was imported as an unsupported placeholder: the workflow can be edited, but it cannot run until this tool is replaced.', '{1!} Tempatnya diisi node pengganti sementara: otomasi bisa diedit, tapi belum bisa dijalankan sampai tool ini diganti.'],
	['KilasFlow has no equivalent of the n8n node {q}.', 'KilasFlow belum punya padanan untuk node n8n "{1}".'],
	[
		'KilasFlow has no equivalent of the n8n node {q}. Install npm package {*} in the sidecar and import the workflow again to run it here.',
		'KilasFlow belum punya padanan untuk node n8n "{1}". Pasang paket npm {2} di sidecar lalu impor lagi otomasi ini supaya node-nya jalan di sini.'
	],
	['KilasFlow imports the n8n node {q}, but not its agent-tool form {q}: there is no {*} tool here yet.', 'KilasFlow bisa mengimpor node n8n "{1}", tapi bentuk tool untuk agent-nya ("{2}") belum ada.'],
	[
		"KilasFlow deliberately does not offer the n8n node {q}. It {*}, and a workflow here runs inside a shared, multi-tenant engine that must not hand its host's {*} to any one workflow.",
		'KilasFlow sengaja tidak menyediakan node n8n "{1}", karena node itu bekerja langsung di server, dan satu server bisa dipakai banyak ruang kerja.'
	],
	[
		'this workflow uses {*} version {*}, which this installation does not have. It was imported at that version and will not run until the version is installed or the node is changed.',
		'Otomasi ini memakai {1} versi {2}, yang tidak ada di server ini. Node-nya diimpor apa adanya dan belum bisa jalan sampai versi itu dipasang atau node-nya diganti.'
	],
	[
		'This node is not connected to any trigger, so n8n never ran it. It was imported switched off, so it does not stop this workflow from running; connect it to a trigger and switch it on if it should run.',
		'Node ini tidak tersambung ke trigger mana pun, jadi n8n juga tidak pernah menjalankannya. Node ini diimpor dalam keadaan mati supaya tidak menghalangi otomasi. Kalau perlu jalan, sambungkan ke trigger lalu nyalakan.'
	],
	['the {q} connection from {q} to {q} was held back because {q} declares no {*} port for it', 'Sambungan "{1}" dari "{2}" ke "{3}" tidak ikut, karena "{4}" tidak punya port {5} untuk itu.'],
	// What to use in place of one.
	[
		"A Workflow Tool (kilasflow.workflowTool) whose sub-workflow runs the {*} node gives the agent the same action, with the parameters it chooses passed in as the sub-workflow's inputs.",
		'Pakai Workflow Tool (kilasflow.workflowTool) dengan sub-workflow yang menjalankan node {1}. Parameter yang dipilih agent masuk sebagai input sub-workflow itu.'
	],
	[
		'Store the file with the Google Drive node (kilasflow.googleDrive) or send it on with the HTTP Request node (kilasflow.httpRequest); rows that only need to persist belong in a Data table (kilasflow.datastore).',
		'Simpan file dengan node Google Drive (kilasflow.googleDrive) atau kirim dengan HTTP Request (kilasflow.httpRequest). Baris data yang hanya perlu disimpan cocok di Data table (kilasflow.datastore).'
	],
	[
		'Start from the Google Drive Trigger node (kilasflow.googleDriveTrigger) for files in Drive, or from a Webhook node (kilasflow.webhook) that the system producing the files calls.',
		'Mulai dari Google Drive Trigger (kilasflow.googleDriveTrigger) untuk file di Drive, atau dari Webhook (kilasflow.webhook) yang dipanggil sistem pembuat file-nya.'
	],
	['Call an HTTP API on the target machine with the HTTP Request node (kilasflow.httpRequest) instead of a shell session.', 'Panggil API HTTP di mesin tujuannya dengan HTTP Request (kilasflow.httpRequest), bukan lewat sesi shell.'],
	[
		'Exchange the files through the Google Drive node (kilasflow.googleDrive), or through an HTTP API on the file host with the HTTP Request node (kilasflow.httpRequest).',
		'Tukar file lewat Google Drive (kilasflow.googleDrive), atau lewat API HTTP di server file-nya dengan HTTP Request (kilasflow.httpRequest).'
	],
	[
		'The closest native node is Extract From File (kilasflow.extractFromFile), which parses every format this node read once the bytes are in the workflow; the path-reading half needs an HTTP Request node beside it.',
		'Yang paling dekat Extract From File (kilasflow.extractFromFile), yang membaca semua format node ini setelah file-nya masuk ke otomasi. Untuk mengambil file-nya, tambahkan HTTP Request sebelumnya.'
	],
	['The closest native node is the Manual Trigger (kilasflow.manual), which is where a run started by hand begins: replace this node with it and keep its wire.', 'Yang paling dekat Manual Trigger (kilasflow.manual), tempat mulai saat otomasi dijalankan sendiri. Ganti node ini dengannya dan biarkan sambungannya.'],
	['Call the X API with the HTTP Request node (kilasflow.httpRequest) and an OAuth2 credential for your X app.', 'Panggil API X dengan HTTP Request (kilasflow.httpRequest) dan credential OAuth2 untuk aplikasi X Anda.'],
	["Call Twilio's REST API with the HTTP Request node (kilasflow.httpRequest), signed by a basic credential holding the account SID and auth token.", 'Panggil REST API Twilio dengan HTTP Request (kilasflow.httpRequest) dan credential basic berisi account SID dan auth token.'],
	[
		"This node only returns n8n's built-in sample customers: a Code node (kilasflow.jsCode) that returns the records you need, or a Data table (kilasflow.datastore) holding them, gives the workflow the same input.",
		'Node ini hanya mengeluarkan contoh pelanggan bawaan n8n. Pakai node Code (kilasflow.jsCode) atau Data table (kilasflow.datastore) yang berisi data yang Anda butuhkan.'
	],
	[
		"n8n's Airtable Trigger polls the table: a Schedule node (kilasflow.schedule) followed by the Airtable node (kilasflow.airtable) searching for recently changed records does the same.",
		'Airtable Trigger di n8n mengecek tabel secara berkala. Schedule (kilasflow.schedule) yang diikuti Airtable (kilasflow.airtable) yang mencari record yang baru berubah hasilnya sama.'
	],
	[
		'Keep the documents in a vector store KilasFlow has: Qdrant Vector Store (kilasflow.vectorStoreQdrant), Pinecone Vector Store (kilasflow.vectorStorePinecone), Postgres PGVector Store (kilasflow.vectorStorePGVector) or Supabase Vector Store (kilasflow.vectorStoreSupabase); an index does not move between stores, so insert the documents there again.',
		'Simpan dokumennya di vector store yang ada di KilasFlow: Qdrant (kilasflow.vectorStoreQdrant), Pinecone (kilasflow.vectorStorePinecone), Postgres PGVector (kilasflow.vectorStorePGVector), atau Supabase (kilasflow.vectorStoreSupabase). Index tidak bisa dipindah antar-store, jadi masukkan lagi dokumennya di sana.'
	],
	[
		"KilasFlow has no tool that lets an agent send the visitor a message, or wait for their answer, partway through its run. Delete this tool and have the agent put what it would have sent into its answer, which the Chat Trigger (kilasflow.chatTrigger) shows when its response mode is lastNode or streaming; a question the agent needs answered becomes its reply, and the visitor's next message continues the conversation.",
		'KilasFlow belum punya tool yang membuat agent mengirim pesan atau menunggu jawaban di tengah jalan. Hapus tool ini dan biarkan agent menulisnya di jawabannya, yang tampil kalau response mode Chat Trigger (kilasflow.chatTrigger) lastNode atau streaming. Pertanyaan dari agent menjadi balasannya, dan pesan berikutnya dari pengunjung melanjutkan percakapan.'
	],
	// Triggers and addresses.
	["n8n's per-node webhook identity is meaningless in this installation; KilasFlow assigns its own webhook binding on activation", 'Alamat webhook dari n8n tidak berlaku di sini. KilasFlow memberi alamatnya sendiri saat otomasi diaktifkan.'],
	[
		'n8n mints its own webhook route and carries no path, so this trigger was given the label {q}. The public URL is a route KilasFlow mints on activation; rename the label freely.',
		'File n8n tidak menyebut alamat trigger ini, jadi diberi label "{1}". Alamat publiknya dibuat KilasFlow saat otomasi diaktifkan, dan labelnya boleh diganti.'
	],
	[
		"n8n registers this trigger's callback with Meta on activation; here you enter the workflow's webhook URL and the credential's verify token in the Meta app's WhatsApp configuration yourself",
		'Di n8n alamat trigger ini didaftarkan ke Meta secara otomatis. Di sini URL webhook otomasi dan verify token dari credential perlu diisi sendiri di pengaturan WhatsApp pada aplikasi Meta.'
	],
	[
		"n8n registers this trigger's callback with Meta on activation; here you enter the workflow's webhook URL and the credential's verify token in the Meta app's WhatsApp configuration yourself; and what became of a message you sent (sent, delivered, read) starts it only when Message status updates names that status, where n8n starts on every one",
		'Di n8n alamat trigger ini didaftarkan ke Meta secara otomatis. Di sini URL webhook otomasi dan verify token dari credential perlu diisi sendiri di pengaturan WhatsApp pada aplikasi Meta. Kabar soal pesan yang dikirim (terkirim, sampai, dibaca) hanya memulai otomasi kalau statusnya dipilih di Message status updates; di n8n semuanya memulai.'
	],
	[
		"n8n built this chat's public address from its webhook id, which means nothing in this installation. KilasFlow gives the chat an address of its own on activation, so every page that embeds the chat and every link shared to it must be updated to the new address",
		'Alamat publik chat dari n8n tidak berlaku di sini. KilasFlow memberi alamat baru saat otomasi diaktifkan, jadi semua halaman dan link yang memakai chat ini perlu diganti ke alamat baru.'
	],
	[
		'this chat is not public, and n8n never asked a private chat\'s visitors to sign in, so its authentication ({*}) had no effect there and was not carried. Choose one again after making the chat public',
		'Chat ini tidak publik, dan n8n tidak meminta login di chat privat, jadi autentikasinya ({1}) tidak berpengaruh dan tidak ikut diimpor. Pilih lagi setelah chat ini dibuat publik.'
	],
	[
		"this MCP Server Trigger served n8n's legacy SSE transport at <path>/sse; this server speaks Streamable HTTP only, at the trigger's own URL, so point MCP clients at that URL",
		'MCP Server Trigger ini dulu memakai SSE di <path>/sse. Di sini hanya ada Streamable HTTP di URL trigger itu sendiri, jadi arahkan client MCP ke URL tersebut.'
	],
	["this trigger was set to fetch every matching mail on every poll; the leased cursor's UID watermark is always on here, so each mail is emitted once", 'Di n8n trigger ini mengambil semua email yang cocok setiap kali mengecek. Di sini setiap email hanya diambil sekali.'],
	[
		"this trigger's resolved format resolves attachments into binary data, which this server's polling framework does not store; it emits the simple shape instead (headers, text and HTML)",
		'Format resolved di trigger ini menyertakan lampiran. Di sini lampiran tidak disimpan, jadi yang keluar bentuk sederhananya: header, teks, dan HTML.'
	],
	["this trigger downloaded attachments as binary data, which this server's polling framework does not store; only the headers and the text and HTML bodies are emitted", 'Di n8n trigger ini mengunduh lampiran. Di sini lampiran tidak disimpan; yang keluar hanya header, teks, dan HTML.'],
	['the n8n Form Trigger option {q} has no KilasFlow equivalent and was not carried', 'Opsi Form Trigger "{1}" tidak ada di KilasFlow dan tidak ikut diimpor.'],
	['this form sets custom CSS; hosted pages here are styled by the server alone, so the page keeps the standard look', 'Form ini punya CSS sendiri. Di sini tampilan halaman diatur server, jadi form memakai tampilan standar.'],
	['this form page sets custom CSS; hosted pages here are styled by the server alone, so the page keeps the standard look', 'Halaman form ini punya CSS sendiri. Di sini tampilan halaman diatur server, jadi form memakai tampilan standar.'],
	[
		"what this form's item says of a file is under fileName, mimeType and fileSize here, where n8n has filename, mimetype and size; change the expressions that read those. The files themselves are in the binary fields n8n puts them in",
		'Keterangan file dari form ini bernama fileName, mimeType, dan fileSize di sini, sedangkan di n8n filename, mimetype, dan size. Ubah expression yang membacanya. File-nya sendiri ada di field binary yang sama seperti di n8n.'
	],
	[
		"this Wait went on when its address was called with {*}, such as from a link in a mail; here only a POST resumes it. For a person's answer, have the Wait wait for a form, or use a node that sends a message and waits for the response",
		'Di n8n Wait ini lanjut saat alamatnya dipanggil dengan {1}, misalnya dari link di email. Di sini hanya POST yang melanjutkannya. Untuk jawaban dari orang, pakai Wait yang menunggu form, atau node yang mengirim pesan lalu menunggu balasan.'
	],
	// The workflow as a whole.
	[
		'n8n workflow settings beyond the timezone, the execution timeout, the error workflow, the execution order and the four execution-saving settings — the caller policy and the rest — have no KilasFlow equivalent yet and were not carried',
		'Yang ikut dari pengaturan otomasi n8n: zona waktu, batas waktu, otomasi error, urutan eksekusi, dan empat pengaturan penyimpanan eksekusi. Sisanya, seperti caller policy, belum ada di KilasFlow.'
	],
	["n8n's error workflow is carried as the workflow ID it named; unless that workflow was imported into this workspace as well, the reference resolves to nothing", 'Otomasi error masih memakai ID dari n8n. Kalau otomasi itu belum diimpor ke ruang kerja ini juga, tidak ada yang dijalankan.'],
	["this workflow disabled n8n's execution timeout, and this server always applies one; the instance's limit applies instead", 'Di n8n batas waktu otomasi ini dimatikan. Server ini selalu memakai batas waktu, jadi batas dari server yang berlaku.'],
	["the sub-workflow is identified by its n8n workflow ID, which does not exist on this server; set this node's Workflow to the KilasFlow workflow that should run", 'Sub-workflow ini disebut dengan ID dari n8n, yang tidak ada di server ini. Pilih otomasi KilasFlow yang harus dijalankan di kolom Workflow.'],
	['the tool calls its workflow by its n8n workflow ID, which does not exist on this server; point the tool at the KilasFlow workflow that should run, or import with the ID mapped', 'Tool ini memanggil otomasi dengan ID dari n8n, yang tidak ada di server ini. Arahkan ke otomasi KilasFlow yang harus dijalankan.'],
	['this tool named no workflow to call, so it imports with nothing to execute. Point it at a workflow before activating.', 'Tool ini tidak menyebut otomasi yang dipanggil. Pilih satu otomasi sebelum diaktifkan.'],
	["this tool carried its workflow as inline JSON, which this server's workflow tool does not implement. Save the JSON as a workflow and point the tool at it before activating.", 'Tool ini membawa otomasi-nya sebagai JSON di dalam node, yang belum didukung di sini. Simpan JSON itu sebagai otomasi, lalu arahkan tool ini ke sana sebelum diaktifkan.'],
	// Empty steps.
	['this Set node has no readable assignments; add at least one field before running the workflow', 'Set ini belum punya field. Tambahkan minimal satu field sebelum otomasi dijalankan.'],
	['this node has no readable conditions; set one before running the workflow', 'Node ini belum punya kondisi. Isi satu sebelum otomasi dijalankan.'],
	['this Switch has no readable rules; add one before running the workflow', 'Switch ini belum punya aturan. Tambahkan satu sebelum otomasi dijalankan.'],
	['this Aggregate lists fields in a shape the importer could not read; add the field names before running the workflow', 'Daftar field di Aggregate ini tidak terbaca. Isi nama field-nya sebelum otomasi dijalankan.'],
	['this WordPress create has no title, which WordPress needs; set one before activating', 'Posting WordPress ini belum punya judul, padahal wajib. Isi sebelum otomasi diaktifkan.'],
	// Expressions and values.
	[
		'the expression {*} cannot be evaluated here, {*}: {*}. Write it another way, or work the value out in a Code node before this one',
		'Expression {1} tidak bisa dihitung di sini ({3}). Tulis dengan cara lain, atau hitung nilainya di node Code sebelum node ini.'
	],
	['this is the expression {*}, and {*} reads {q} as it is written, without evaluating an expression in it. Set a fixed value before activating', 'Isinya expression {1}, padahal {2} membaca "{3}" apa adanya tanpa menghitungnya. Isi dengan nilai tetap sebelum otomasi diaktifkan.'],
	[
		'the column {q} holds the text {*}, which is not set to be an expression, so n8n writes it into the cell as it stands, and so does this server. If a value was meant, write the expression again, and check that the node it names is in this workflow',
		'Kolom "{1}" berisi teks {2} yang tidak ditandai sebagai expression, jadi teks itu yang ditulis ke sel, sama seperti di n8n. Kalau maksudnya sebuah nilai, tulis lagi expression-nya dan cek apakah node yang disebut ada di otomasi ini.'
	],
	[
		'version {*} of this node writes what an expression gives without converting it, and so do the rows here. The editor shows them as text: if you change the fields of this node, choose the type of each list, object, number or boolean again',
		'Node versi {1} ini menulis hasil expression tanpa mengubah tipenya, dan di sini juga begitu. Editor menampilkannya sebagai teks: kalau field node ini diubah, pilih lagi tipe untuk setiap list, object, angka, atau boolean.'
	],
	[
		"in n8n an item that gets a file keeps the fields it had, and here it holds the file alone: where a later node reads one of them from $json, read it from the node before this one, as $('Name').item.json.field",
		"Di n8n, item yang mendapat file tetap menyimpan field lamanya. Di sini isinya hanya file. Kalau node berikutnya membaca field itu dari $json, ambil dari node sebelum ini, misalnya $('Nama').item.json.field."
	],
	[
		'a text or a number in the list {q} lands in a field that n8n calls {q} and this node {q}. If the list holds such values and not objects, change what reads the field to {{ $json.{*} }}',
		'Teks atau angka di list "{1}" masuk ke field yang di n8n bernama "{2}" dan di sini "{3}". Kalau isi list-nya memang teks atau angka, ubah yang membacanya menjadi {{ $json.{4} }}.'
	],
	[
		"texts are sorted with capital letters first here (Zoe, adam), and n8n ignores case (adam, Zoe). Numbers and dates sort alike. For n8n's order, sort by a field that holds the text in lower case",
		'Di sini teks berhuruf besar diurutkan lebih dulu (Zoe, adam), sedangkan n8n mengabaikan besar kecil huruf (adam, Zoe). Angka dan tanggal sama saja. Supaya sama dengan n8n, urutkan dengan field yang berisi teks huruf kecil.'
	],
	['a list with nothing in it is not an empty text here, and in n8n it is. If the value can be a list, compare it as an Array instead', 'Di sini list kosong tidak dianggap teks kosong, sedangkan di n8n iya. Kalau nilainya bisa berupa list, bandingkan sebagai Array.'],
	["this node gathered only some of each item's fields, and this server's Aggregate gathers whole items; put an Edit Fields node before it to keep the fields you want", 'Di n8n node ini hanya mengumpulkan sebagian field dari tiap item. Aggregate di sini mengumpulkan seluruh item; taruh node Edit Fields sebelumnya untuk memilih field-nya.'],
	['this Merge matched {q} against {q}; KilasFlow matches one field name across every input, so {q} was used', 'Merge ini mencocokkan "{1}" dengan "{2}". KilasFlow memakai satu nama field untuk semua input, jadi yang dipakai "{3}".'],
	[
		'this Merge declared {n} inputs and {n} are connected ({*}); it appends, so the unconnected inputs added nothing and were removed: it now has {n} inputs, in the same order, and exports that way',
		'Merge ini punya {1} input, tapi yang tersambung hanya {2} ({3}). Input yang kosong dihapus karena tidak menambah apa-apa, jadi sekarang ada {4} input dengan urutan yang sama.'
	],
	// HTTP Request.
	[
		'n8n pauses between batches of requests; this server sends one request per item, one after another with no pause between them, so add a loop and a wait if the service limits how fast it is called',
		'n8n memberi jeda di antara kelompok request. Di sini request dikirim satu per item tanpa jeda, jadi tambahkan loop dan Wait kalau layanannya membatasi kecepatan.'
	],
	["n8n's request pagination is not implemented here; the node sends one request and returns its response, so add a loop node for the remaining pages", 'Pagination dari n8n belum ada di sini: node ini mengirim satu request saja. Tambahkan node loop untuk halaman berikutnya.'],
	[
		'this node skipped TLS certificate checks; this server always verifies certificates, so the request goes out verified, and an endpoint with a self-signed or private certificate will fail until its certificate is trusted',
		'Di n8n node ini melewati pengecekan sertifikat TLS. Di sini sertifikat selalu dicek, jadi alamat dengan sertifikat buatan sendiri akan gagal sampai sertifikatnya dipercaya server.'
	],
	['where a selector matches several elements, the text of all of them is joined here, and n8n takes the first. For the first alone, make the selector match one element, or turn on Return Array and use [0]', 'Kalau selector cocok dengan beberapa elemen, di sini semua teksnya digabung, sedangkan n8n mengambil yang pertama. Untuk yang pertama saja, buat selector-nya cocok dengan satu elemen, atau nyalakan Return Array lalu pakai [0].'],
	// Files.
	[
		"this node reads and writes files only in the tenant's own folder under the server's files.root, and is off on a server whose operator has not set it (KILASFLOW_FILES_ROOT). A path starting with / means that folder, not the machine's root, so files the workflow expects (such as /data) have to be placed there. fileSize is a number of bytes, where n8n writes a size like 1.2 kB",
		'Node ini hanya membaca dan menulis file di folder milik ruang kerja ini, dan baru aktif kalau pengelola server mengisi KILASFLOW_FILES_ROOT. Path yang diawali / berarti folder itu, bukan root server, jadi file yang dibutuhkan otomasi (misalnya di /data) harus ditaruh di sana. fileSize berupa jumlah byte, sedangkan n8n menulis seperti 1.2 kB.'
	],
	[
		"this Extract From File moves the file into a field as base64 text, and here the field holds an object with that text in dataBase64 and the file's type in mimeType: where a later node reads $json.{*}, write $json.{*}.dataBase64",
		'Extract From File ini menaruh file ke field sebagai teks base64. Di sini field itu berisi object: teksnya di dataBase64 dan tipe file di mimeType. Kalau node berikutnya membaca $json.{1}, tulis $json.{2}.dataBase64.'
	],
	[
		'this Extract From File reads an Excel 97-2003 workbook (.xls, the binary BIFF format), which this server has no reader for: it reads XLSX, ODS and CSV. Save the file in one of those formats where it is made and choose that operation, or the run fails',
		'Extract From File ini membaca Excel lama (.xls), yang tidak bisa dibaca di sini. Yang bisa: XLSX, ODS, dan CSV. Simpan file-nya dalam salah satu format itu lalu pilih operasinya, kalau tidak langkah ini gagal.'
	],
	[
		"this node drew its text in the default font of the machine n8n ran on; KilasFlow's Edit Image node draws in the Go Regular typeface it ships, so the letters' shapes and widths differ",
		'Di n8n teks digambar dengan font bawaan servernya. Edit Image di KilasFlow memakai font Go Regular, jadi bentuk dan lebar hurufnya berbeda.'
	],
	["this node reported everything its image library knew about the picture; KilasFlow's Edit Image node reports format, Geometry and size (width and height) only", 'Di n8n node ini melaporkan semua keterangan gambar. Edit Image di KilasFlow hanya melaporkan format, Geometry, dan ukuran (lebar dan tinggi).'],
	[
		"the command runs where KilasFlow runs, as its user, and starts in this workspace's files folder, the one Read/Write Files from Disk uses. The programs it calls, and files it names by a path from the machine's root, have to be there. It gets a clean environment without n8n's or this server's own variables",
		'Perintah ini berjalan di server tempat KilasFlow jalan, mulai dari folder file ruang kerja ini. Program dan file yang dipakainya harus ada di sana. Variabel environment milik n8n atau server ini tidak ikut.'
	],
	[
		'the command holds an expression, and the shell runs whatever text it turns into: a quote, a $( ) or a ; in the data is a command of its own. It was imported as written. Where the data comes from somebody else, add it under Variables and write "$NAME" in the command',
		'Perintah ini berisi expression, dan shell menjalankan apa pun hasilnya: tanda kutip, $( ), atau ; di dalam data bisa menjadi perintah sendiri. Diimpor apa adanya. Kalau datanya dari orang lain, taruh di Variables lalu tulis "$NAMA" di perintahnya.'
	],
	// AI models, agents and their parts.
	['this prompt row carried an image, which this server\'s chain does not implement. The row was dropped and the chain runs on its text rows.', 'Baris prompt ini berisi gambar, yang belum didukung chain di sini. Baris itu dibuang dan chain jalan dengan baris teksnya.'],
	['this chain processed items in parallel batches, which this server does not implement. The batching options were dropped and items run in order.', 'Di n8n chain ini memproses item secara paralel. Di sini item diproses berurutan, dan pengaturan batch-nya tidak ikut.'],
	['the node names no model, which n8n reads as its default at this version, {*}; that model was written explicitly so the node names what it will call', 'Node ini tidak menyebut model, yang di n8n berarti memakai {1}. Model itu sekarang ditulis jelas di node ini.'],
	[
		'the node names no model, which n8n reads as its default at this version, {*}; that model was written explicitly, because vectors from another model would not match the stored ones',
		'Node ini tidak menyebut model, yang di n8n berarti memakai {1}. Model itu sekarang ditulis jelas, karena vektor dari model lain tidak akan cocok dengan yang sudah tersimpan.'
	],
	[
		'the node names no model, which n8n reads as its default, {*}; that model was written explicitly, because vectors from another model would not match the stored ones',
		'Node ini tidak menyebut model, yang di n8n berarti memakai {1}. Model itu sekarang ditulis jelas, karena vektor dari model lain tidak akan cocok dengan yang sudah tersimpan.'
	],
	["this model's endpoint came from an n8n credential, which does not import; the base URL was set to {*} — point it at your deployment before running the workflow", 'Alamat model ini ada di credential n8n, yang tidak ikut diimpor. Base URL diisi {1}; ganti ke alamat Anda sebelum otomasi dijalankan.'],
	[
		"this model's endpoint came from an n8n credential, which does not import; the base URL was set to {*} — point it at your deployment before running the workflow. No credential is needed: Ollama authenticates nobody",
		'Alamat model ini ada di credential n8n, yang tidak ikut diimpor. Base URL diisi {1}; ganti ke alamat Anda sebelum otomasi dijalankan. Ollama tidak butuh credential.'
	],
	[
		"this model's endpoint came from an n8n credential, which does not import; the base URL was set to {*} — point it at your deployment before running the workflow; attach a local {*} credential holding the same secret n8n kept in {*}",
		'Alamat model ini ada di credential n8n, yang tidak ikut diimpor. Base URL diisi {1}; ganti kalau Anda memakai alamat lain. Pasang credential {2} di sini, dengan kunci yang sama seperti {3} di n8n.'
	],
	[
		"this node's Ollama address came from an n8n credential, which does not import; the base URL was set to {*}, Ollama's OpenAI-compatible API on its default port — point it at your Ollama server before running. No credential is needed: Ollama authenticates nobody",
		'Alamat Ollama ada di credential n8n, yang tidak ikut diimpor. Base URL diisi {1}; ganti ke server Ollama Anda sebelum dijalankan. Ollama tidak butuh credential.'
	],
	["the {q} option has no counterpart on this server's OpenAI-compatible chat model and was not carried; the model runs with the provider's own default for it", 'Opsi "{1}" tidak ada di model chat di sini dan tidak ikut diimpor. Model memakai nilai bawaan penyedianya.'],
	["this node asked for the provider's raw response shape; the simplified completion is always emitted here", 'Di n8n node ini meminta respons mentah dari penyedia. Di sini yang keluar selalu bentuk ringkasnya.'],
	["the node's output-parser switch was on with no parser connected, which n8n runs as plain text; the switch was not carried and the node answers the same way here", 'Di n8n output parser dinyalakan tanpa ada parser yang tersambung, jadi jawabannya teks biasa. Di sini juga begitu, hanya tombolnya yang tidak ikut.'],
	["this parser used n8n's built-in example, which was not stored in the export; n8n's own default example was applied, so edit it to the shape this parser should return", 'Parser ini memakai contoh bawaan n8n, yang tidak tersimpan di file. Contoh bawaan itu sudah diisikan; ubah sesuai bentuk jawaban yang diinginkan.'],
	["the Auto-fixing Output Parser {q} was merged into the parser it wrapped ({q}): this server's parser carries its own repair loop, so the wrapper's retries run inside it", 'Auto-fixing Output Parser "{1}" digabung ke parser yang dibungkusnya ("{2}"), karena parser di sini sudah bisa memperbaiki jawabannya sendiri.'],
	[
		"the model {q} powered this Auto-fixing Output Parser's repair loop. This server's parser repairs with the schema's own validation errors through the chain's model, so the separate repair model is not connected",
		'Model "{1}" dipakai untuk memperbaiki jawaban di Auto-fixing Output Parser. Di sini perbaikannya lewat model milik chain, jadi model terpisah itu tidak disambungkan.'
	],
	["this model only powered an Auto-fixing Output Parser's repair loop, which the parser it wrapped now runs through the chain's own model, so it was left out: it would have stood wired to nothing", 'Model ini hanya dipakai untuk memperbaiki jawaban di Auto-fixing Output Parser. Di sini itu dikerjakan model milik chain, jadi model ini tidak ikut diimpor.'],
	[
		'this extractor took its attributes from {*}, and {*}. The extractor here takes a list of texts, numbers and booleans: add the attributes on the node before activating, or use a Basic LLM Chain with a Structured Output Parser, which takes the example or schema as it is',
		'Atribut extractor ini di n8n diambil dari contoh atau schema yang tidak bisa diubah menjadi daftar teks, angka, dan boolean. Tambahkan atributnya di node ini sebelum diaktifkan, atau pakai Basic LLM Chain dengan Structured Output Parser yang menerima contoh atau schema apa adanya.'
	],
	["n8n generates this tool's description from its operation when none is written; this server needs one written, so it was set to {q}. Describe when the model should call the tool.", 'n8n membuat deskripsi tool ini otomatis. Di sini deskripsi harus ditulis, jadi diisi "{1}". Jelaskan kapan model perlu memakai tool ini.'],
	[
		"this tool reached its MCP server over SSE; this server's client speaks the streamable HTTP transport, so point the Server URL at the server's streamable HTTP endpoint (usually /mcp)",
		'Tool ini dulu menghubungi server MCP lewat SSE. Di sini yang dipakai Streamable HTTP, jadi isi Server URL dengan endpoint itu (biasanya /mcp).'
	],
	['this MCP tool named no server endpoint, so it imports with nothing to call; set the Server URL before activating.', 'Tool MCP ini belum punya alamat server. Isi Server URL sebelum diaktifkan.'],
	[
		"this tool started its MCP server as a local command (stdio) named in its n8n credential {*}. KilasFlow never starts a process for a workflow: it runs many tenants' workflows, embedded in other products, and a workflow that names a command would run whatever its author wrote on the server's host. Serve the MCP server over streamable HTTP (many servers can, or run it behind an MCP gateway), then set Server URL to that endpoint and attach an HTTP credential if it needs a token, before activating.",
		'Di n8n tool ini menjalankan server MCP sebagai perintah lokal (stdio) dari credential {1}. Demi keamanan, KilasFlow tidak menjalankan perintah dari otomasi. Jalankan server MCP itu lewat Streamable HTTP atau di belakang gateway MCP, lalu isi Server URL dan pasang credential HTTP kalau butuh token, sebelum diaktifkan.'
	],
	[
		"this tool listed the MCP server's tools for the agent, and {q} ran them. KilasFlow's MCP Client Tool offers the agent each of the server's tools with its description and arguments, so {q} now does both, and this node was imported switched off: switched on it would offer the agent the same tools a second time.",
		'Di n8n tool ini menampilkan daftar tool dari server MCP dan "{1}" yang menjalankannya. Di KilasFlow "{2}" mengerjakan keduanya, jadi node ini diimpor dalam keadaan mati supaya tool-nya tidak muncul dua kali.'
	],
	[
		"in n8n the model called this one tool with the name of the server tool to run. KilasFlow's MCP Client Tool offers each of the server's tools to the agent as a tool of its own, under the server's name for it and with its own arguments; a system prompt that tells the model to call {*} should name the server's tools instead.",
		'Di n8n model memanggil satu tool ini sambil menyebut nama tool di server. Di KilasFlow setiap tool dari server tampil sendiri dengan nama aslinya, jadi system prompt yang menyuruh model memanggil {1} perlu diganti dengan nama-nama tool itu.'
	],
	[
		"n8n sent this model's prompt to Hugging Face's text-generation task, which no inference provider serves any more; this server sends it to the router's OpenAI-compatible chat completions instead, so the model has to be a chat (instruct) model an inference provider serves — check it on the model's Hub page under Inference Providers",
		'n8n memakai text-generation di Hugging Face, yang sudah tidak dilayani penyedia mana pun. Di sini prompt dikirim ke chat completions, jadi modelnya harus model chat (instruct) yang tersedia di Inference Providers pada halaman modelnya.'
	],
	['this step asked {*}, which OpenAI shut down on 12 May 2026; it now asks {*}, whose pictures, sizes and prices differ', 'Langkah ini memakai {1}, yang dimatikan OpenAI pada 12 Mei 2026. Sekarang yang dipakai {2}, dengan hasil gambar, ukuran, dan harga yang berbeda.'],
	['this step asked for the {*} style, which only DALL·E 3 took; it is not sent', 'Langkah ini meminta gaya {1}, yang hanya ada di DALL·E 3, jadi tidak ikut dikirim.'],
	[
		"the n8n OpenAI node's {*}/{*} operation calls OpenAI's Assistants API, which OpenAI shut down on August 26, 2026, so this step no longer runs anywhere. Rebuild it as an AI Agent with an OpenAI Chat Model: put the assistant's instructions in the agent's system message, its file search in a vector store tool, and its conversation in a chat memory",
		'Operasi {1}/{2} ini memakai Assistants API, yang dimatikan OpenAI pada 26 Agustus 2026, jadi tidak jalan lagi di mana pun. Ganti dengan AI Agent dan OpenAI Chat Model: instruksi asisten ke system message, pencarian file ke tool vector store, dan percakapan ke chat memory.'
	],
	[
		"the n8n OpenAI node's {*}/{*} operation has no equivalent on this server's OpenAI node. It messages a model (text/message), reads or draws an image (image/analyze, image/generate), and transcribes, translates or speaks audio (audio/transcribe, audio/translate, audio/generate); rebuild the step around one of those or an HTTP Request before activating",
		'Operasi {1}/{2} tidak ada di node OpenAI di sini. Yang ada: pesan ke model, membaca atau membuat gambar, dan mentranskrip, menerjemahkan, atau membuat audio. Ganti langkah ini dengan salah satunya atau dengan HTTP Request sebelum diaktifkan.'
	],
	// Vector stores and their documents.
	['the items {q} sends to {q} arrive on its data loader {q} instead: in KilasFlow an insert-mode vector store receives documents from its loader rather than items on main', 'Item dari "{1}" ke "{2}" sekarang masuk lewat data loader-nya, "{3}", karena di KilasFlow vector store yang menyimpan dokumen menerimanya dari loader.'],
	[
		"the loader here stores each file as one text. n8n's makes a document of each page of a PDF, each row of a CSV and each value of a JSON file, so the chunks are cut elsewhere. A Word or EPUB file fails the step",
		'Loader di sini menyimpan setiap file sebagai satu teks. n8n memecah per halaman PDF, baris CSV, atau nilai JSON, jadi potongannya berbeda. File Word atau EPUB membuat langkah ini gagal.'
	],
	[
		"n8n loads each whole item, its JSON written out as lines of text; here the document is the item's JSON as it is, so it holds the same values and is cut into other chunks. To store one field, such as {{ $json.text }}, set Text to it",
		'n8n menyimpan seluruh item sebagai baris teks. Di sini dokumennya berupa JSON item itu, jadi isinya sama tapi potongannya berbeda. Untuk menyimpan satu field saja, isi Text dengan field itu, misalnya {{ $json.text }}.'
	],
	[
		"n8n counts this splitter's tokens with the cl100k_base tokenizer; this server estimates them (a word, up to three digits, a run of punctuation or of whitespace is one token, and a piece longer than 8 characters is one token per 4), so chunks are about the same size but break in different places",
		'n8n menghitung token dengan cl100k_base, sedangkan di sini jumlahnya diperkirakan. Ukuran potongannya kira-kira sama, tapi titik potongnya berbeda.'
	],
	["the {q} setting has no counterpart on this server's Qdrant store and was not carried", 'Pengaturan "{1}" tidak ada di Qdrant di sini dan tidak ikut diimpor.'],
	["the store names no table; it reads and writes {*}, the table Supabase's guide creates, until you name one", 'Nama tabelnya belum diisi. Sampai diisi, yang dipakai {1}, tabel dari panduan Supabase.'],
	// Apps and databases.
	["n8n appends a line crediting the workflow to this message; this server's Slack node sends the message as written, without it", 'n8n menambahkan satu baris keterangan di akhir pesan ini. Di sini pesan dikirim apa adanya, tanpa baris itu.'],
	["the limit was left at n8n's default, which the file does not record; this server's Slack node returns up to 100. Set Limit before activating if it should be another number.", 'Limit memakai bawaan n8n yang tidak tercatat di file. Di sini paling banyak 100. Isi Limit kalau perlu angka lain.'],
	["this server's Gmail node lists at most {n} results per run, which may be fewer than this node asked for", 'Gmail di sini menampilkan paling banyak {1} hasil sekali jalan, yang bisa lebih sedikit dari permintaan node ini.'],
	["this server's Google Calendar node answers every field of an event rather than the ones the Fields option named", 'Google Calendar di sini mengembalikan semua field acara, bukan hanya yang dipilih di opsi Fields.'],
	["the n8n Telegram option {q} has no equivalent in this server's Telegram node and was not carried", 'Opsi Telegram "{1}" tidak ada di sini dan tidak ikut diimpor.'],
	['the n8n option {q} has no KilasFlow equivalent and was not carried', 'Opsi "{1}" tidak ada di KilasFlow dan tidak ikut diimpor.'],
	[
		"n8n writes a tool's values as typed, so a value that starts with = becomes a formula. This server's Google Sheets tool always writes RAW, whatever Cell format says, so a value a model supplies stays text.",
		'Di n8n, nilai yang diawali = menjadi rumus. Tool Google Sheets di sini selalu menulis apa adanya, jadi nilai dari model tetap teks.'
	],
	[
		"this node's range {q} names no tab, so n8n used the spreadsheet's first tab. Here it uses the tab whose id is 0, which is the first tab a spreadsheet starts with: choose the tab if the first one was since deleted or moved.",
		'Range "{1}" tidak menyebut tab, jadi n8n memakai tab pertama. Di sini yang dipakai tab dengan id 0, yaitu tab pertama saat spreadsheet dibuat. Pilih tab-nya kalau tab itu sudah dihapus atau dipindah.'
	],
	["this node matched the item's fields to the column names in {*} only; the native node uses the whole header row of the tab, so a field named like a column outside that range is written too.", 'Di n8n field dicocokkan hanya dengan nama kolom di {1}. Di sini seluruh baris judul tab dipakai, jadi field yang sama dengan kolom di luar range itu ikut ditulis.'],
	["n8n's version 1 read the range once whatever number of items came in; the native node reads it for each item, so turn on Execute once in the step's settings if more than one item reaches it.", 'Di n8n versi 1, range dibaca sekali berapa pun item yang masuk. Di sini dibaca untuk setiap item, jadi nyalakan Execute once di pengaturan langkah kalau item yang masuk lebih dari satu.'],
	["n8n's version 1 left out the fields of empty cells and skipped empty rows; the native node returns every row of the range, with an empty value for an empty cell and the row's number as row_number.", 'Di n8n versi 1, sel dan baris kosong dilewati. Di sini semua baris dikembalikan: sel kosong menjadi nilai kosong, dan nomor barisnya ada di row_number.'],
	[
		"this node writes each of the item's fields to the column of the same name and carries no list of the table's columns, which n8n reads when it runs. This server keeps that list in the node: attach the credential, open Columns and load them, before activating",
		'Node ini menulis setiap field ke kolom dengan nama yang sama, tapi daftar kolomnya tidak ada di file. Sebelum diaktifkan, pasang credential-nya, buka Columns, lalu muat daftar kolomnya.'
	],
	[
		"this query's text is built by an expression, so a value from an earlier node would become SQL, and the node refuses to run it. Write the query with $1, $2 placeholders and put the values in Query parameters before activating",
		'Query ini disusun dengan expression, jadi nilai dari node sebelumnya bisa menjadi perintah SQL, dan node ini menolaknya. Tulis query dengan $1, $2 lalu taruh nilainya di Query parameters sebelum diaktifkan.'
	],
	[
		"this tool builds its SQL from an expression, so the model (through $fromAI) or upstream data writes part of the statement. This server's PostgreSQL tool only runs SQL the author wrote: put $1, $2 placeholders in the query and the values in Query parameters, or use the select, insert, update or delete operation, before activating.",
		'SQL di tool ini disusun dengan expression, jadi model atau data sebelumnya ikut menulis perintahnya. Tool PostgreSQL di sini hanya menjalankan SQL yang ditulis pembuatnya: pakai $1, $2 dan taruh nilainya di Query parameters, atau pakai operasi select, insert, update, atau delete, sebelum diaktifkan.'
	],
	["no person is chosen: the post is made as the member the credential's token belongs to, which needs a token granted the openid and profile scopes", 'Orangnya belum dipilih, jadi posting dibuat atas nama pemilik token di credential. Token itu butuh izin openid dan profile.'],
	[
		"the node returns this server's own workflow and execution objects rather than n8n's: a workflow's tags are names, its nodes and connections are KilasFlow's document form, and an execution's status reads succeeded, failed, waiting, running, queued or cancelled, with its run data under data when Include execution details is on; check the expressions that read its output",
		'Hasil node ini mengikuti bentuk otomasi dan eksekusi KilasFlow, bukan n8n. Misalnya tag berupa nama, dan statusnya succeeded, failed, waiting, running, queued, atau cancelled. Cek expression yang membaca hasilnya.'
	]
];
