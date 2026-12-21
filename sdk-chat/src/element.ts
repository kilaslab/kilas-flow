/**
 * Side-effect entry: importing this file registers `<kilasflow-chat>`.
 *
 * ```html
 * <script type="module" src="https://kf.example.com/chat-widget/v1/element.js"></script>
 * ```
 *
 * To register under another tag name, import `defineChatElement` from the
 * package's main entry instead.
 */
import { defineChatElement } from './custom-element.js';

export type { KilasFlowChatElement } from './custom-element.js';

defineChatElement();
