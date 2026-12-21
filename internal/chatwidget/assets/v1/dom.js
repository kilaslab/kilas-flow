/**
 * Creates an element with a class, text content and attributes. There is
 * deliberately no way to pass HTML: every string becomes a text node or an
 * attribute value.
 */
export function el(doc, tag, props = {}, children = []) {
    const element = doc.createElement(tag);
    if (props.class)
        element.className = props.class;
    if (props.text !== undefined)
        element.textContent = props.text;
    if (props.attrs)
        for (const [name, value] of Object.entries(props.attrs))
            element.setAttribute(name, value);
    for (const child of children)
        if (child)
            element.append(child);
    return element;
}
