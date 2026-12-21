/**
 * Side-effect entry of the hosted chat page: mounts the chat the page's JSON
 * configuration describes. The server loads it as
 * `<script type="module" nonce="…" src="/chat-widget/v1/hosted.js">`; module
 * scripts run after the document is parsed, so the container and the
 * configuration are already there.
 */
import { mountHostedChat } from './hosted-page.js';

mountHostedChat(document);
