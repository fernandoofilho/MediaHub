document.querySelectorAll("[data-copy]").forEach((button) => {
    button.addEventListener("click", async () => {
        const value = button.getAttribute("data-copy") || "";
        const previous = button.textContent;
        const copied = await writeClipboard(value);
        if (!copied) {
            const node = button.parentElement ? button.parentElement.querySelector(".url") : null;
            if (node) {
                const range = document.createRange();
                range.selectNodeContents(node);
                const selection = window.getSelection();
                selection.removeAllRanges();
                selection.addRange(range);
            }
        }
        button.textContent = copied ? "Copiado" : "Selecionado";
        setTimeout(() => {
            button.textContent = previous;
        }, 1200);
    });
});

async function writeClipboard(value) {
    if (navigator.clipboard && window.isSecureContext) {
        try {
            await navigator.clipboard.writeText(value);
            return true;
        } catch (err) {
            return copyWithCommand(value);
        }
    }
    return copyWithCommand(value);
}

function copyWithCommand(value) {
    const area = document.createElement("textarea");
    area.value = value;
    area.setAttribute("readonly", "");
    area.style.position = "fixed";
    area.style.top = "0";
    area.style.left = "0";
    document.body.appendChild(area);
    area.focus();
    area.select();
    let ok = false;
    try {
        ok = document.execCommand("copy");
    } catch (err) {
        ok = false;
    }
    area.remove();
    return ok;
}

document.querySelectorAll("form[data-confirm]").forEach((form) => {
    form.addEventListener("submit", (event) => {
        const message = form.getAttribute("data-confirm") || "Confirmar?";
        if (!window.confirm(message)) {
            event.preventDefault();
        }
    });
});
