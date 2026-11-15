export function setup() {
    const dialog = document.querySelector('.add-bookmark-dialog');
    if (!dialog) return;

    const form = dialog.querySelector('.add-bookmark-form');
    const dialogTitle = dialog.querySelector('.bookmark-dialog-title');
    const submitBtn = dialog.querySelector('.bookmark-submit-btn');
    const deleteBtn = dialog.querySelector('.bookmark-delete-btn');
    const closeBtn = dialog.querySelector('.glance-dialog-close');
    const cancelBtn = dialog.querySelector('.glance-dialog-cancel');
    const errorEl = dialog.querySelector('.bookmark-error');

    const modeInput = dialog.querySelector('.bookmark-mode');
    const origGroupInput = dialog.querySelector('.bookmark-orig-group');
    const origTitleInput = dialog.querySelector('.bookmark-orig-title');
    const origUrlInput = dialog.querySelector('.bookmark-orig-url');

    const groupSelect = dialog.querySelector('.bookmark-group-select');
    const customGroupInput = dialog.querySelector('.bookmark-custom-group');
    const titleInput = dialog.querySelector('.bookmark-title');
    const urlInput = dialog.querySelector('.bookmark-url');
    const iconInput = dialog.querySelector('.bookmark-icon');
    const iconFileInput = dialog.querySelector('.bookmark-icon-upload-input');
    const iconPreviewBox = dialog.querySelector('.bookmark-icon-preview-box');
    const iconPreviewImg = dialog.querySelector('.bookmark-icon-preview');
    const iconsDataList = document.getElementById('local-icons-list');

    const reloadBookmarksView = async () => {
        if (typeof window.refreshPage === 'function') {
            try {
                await window.refreshPage();
                return;
            } catch (err) {
                console.error("Błąd dynamicznego odświeżania strony:", err);
            }
        }
        window.location.reload();
    };

    const loadLocalIcons = async () => {
        if (!iconsDataList) return;
        try {
            const baseURL = window.pageData?.baseURL || '';
            const res = await fetch(`${baseURL}/api/icons/list`);
            if (res.ok) {
                const list = await res.json();
                iconsDataList.innerHTML = '';
                list.forEach(item => {
                    const opt = document.createElement('option');
                    opt.value = item.name;
                    opt.textContent = item.name;
                    iconsDataList.appendChild(opt);
                });
            }
        } catch (e) {
            // ignore
        }
    };
    loadLocalIcons();

    const updateIconPreview = (val) => {
        val = (val || '').trim();
        if (!val || !iconPreviewBox || !iconPreviewImg) {
            if (iconPreviewBox) iconPreviewBox.classList.add('hidden');
            return;
        }

        let previewUrl = val;
        if (!val.startsWith('http://') && !val.startsWith('https://') && !val.startsWith('/')) {
            const baseURL = window.pageData?.baseURL || '';
            let iconName = val;
            if (val.startsWith('local:') || val.startsWith('custom:') || val.startsWith('icons:')) {
                iconName = val.split(':')[1];
            }
            if (!iconName.includes('.')) {
                iconName += '.svg';
            }
            previewUrl = `${baseURL}/assets/icons/${iconName}`;
        }

        iconPreviewImg.src = previewUrl;
        iconPreviewImg.onerror = () => {
            if (iconPreviewBox) iconPreviewBox.classList.add('hidden');
        };
        iconPreviewImg.onload = () => {
            if (iconPreviewBox) iconPreviewBox.classList.remove('hidden');
        };
    };

    if (iconInput) {
        iconInput.addEventListener('input', () => updateIconPreview(iconInput.value));
        iconInput.addEventListener('change', () => updateIconPreview(iconInput.value));
    }

    if (iconFileInput) {
        iconFileInput.addEventListener('change', async (e) => {
            const file = e.target.files?.[0];
            if (!file) return;

            const formData = new FormData();
            formData.append('file', file);

            try {
                const baseURL = window.pageData?.baseURL || '';
                const res = await fetch(`${baseURL}/api/icons/upload`, {
                    method: 'POST',
                    body: formData
                });
                if (!res.ok) {
                    const txt = await res.text();
                    throw new Error(txt || 'Błąd uploadu ikony');
                }
                const data = await res.json();
                if (data.name && iconInput) {
                    iconInput.value = data.name;
                    updateIconPreview(data.name);
                }
                await loadLocalIcons();
            } catch (err) {
                alert(err.message || 'Nie udało się wgrać ikony');
            } finally {
                iconFileInput.value = '';
            }
        });
    }

    const resetDialog = () => {
        if (form) form.reset();
        if (customGroupInput) customGroupInput.classList.add('hidden');
        if (iconPreviewBox) iconPreviewBox.classList.add('hidden');
        if (iconPreviewImg) iconPreviewImg.src = '';
        if (errorEl) {
            errorEl.classList.add('hidden');
            errorEl.textContent = '';
        }
        if (submitBtn) {
            submitBtn.disabled = false;
        }
    };

    // Obsługa przycisku Dodaj zakładkę
    const addButtons = document.querySelectorAll('.add-bookmark-trigger-btn');
    addButtons.forEach(btn => {
        btn.addEventListener('click', () => {
            resetDialog();
            if (dialogTitle) dialogTitle.textContent = "Dodaj nową zakładkę";
            if (submitBtn) submitBtn.textContent = "Dodaj zakładkę";
            if (deleteBtn) deleteBtn.classList.add('hidden');
            if (modeInput) modeInput.value = "add";
            if (origGroupInput) origGroupInput.value = "";
            if (origTitleInput) origTitleInput.value = "";
            if (origUrlInput) origUrlInput.value = "";

            dialog.showModal();
            if (titleInput) titleInput.focus();
        });
    });

    // Obsługa przycisków Edytuj zakładkę
    const editButtons = document.querySelectorAll('.edit-bookmark-trigger-btn');
    editButtons.forEach(btn => {
        btn.addEventListener('click', (e) => {
            e.stopPropagation();
            resetDialog();

            const group = btn.dataset.group || '';
            const title = btn.dataset.title || '';
            const url = btn.dataset.url || '';
            const icon = btn.dataset.icon || '';

            if (dialogTitle) dialogTitle.textContent = "Edytuj zakładkę";
            if (submitBtn) submitBtn.textContent = "Zapisz zmiany";
            if (deleteBtn) deleteBtn.classList.remove('hidden');
            if (modeInput) modeInput.value = "edit";
            if (origGroupInput) origGroupInput.value = group;
            if (origTitleInput) origTitleInput.value = title;
            if (origUrlInput) origUrlInput.value = url;

            if (titleInput) titleInput.value = title;
            if (urlInput) urlInput.value = url;
            if (iconInput) iconInput.value = icon;
            updateIconPreview(icon);

            if (groupSelect) {
                let optionFound = false;
                for (let i = 0; i < groupSelect.options.length; i++) {
                    if (groupSelect.options[i].value === group) {
                        groupSelect.selectedIndex = i;
                        optionFound = true;
                        break;
                    }
                }
                if (!optionFound) {
                    groupSelect.value = '__NEW_GROUP__';
                    if (customGroupInput) {
                        customGroupInput.value = group;
                        customGroupInput.classList.remove('hidden');
                    }
                }
            }

            dialog.showModal();
            if (titleInput) titleInput.focus();
        });
    });

    // Zamykanie modala po kliknięciu w tło
    dialog.addEventListener('click', (e) => {
        if (e.target === dialog) {
            dialog.close();
        }
    });

    if (closeBtn) closeBtn.addEventListener('click', () => dialog.close());
    if (cancelBtn) cancelBtn.addEventListener('click', () => dialog.close());

    // Zmiana wyboru grupy
    if (groupSelect && customGroupInput) {
        groupSelect.addEventListener('change', () => {
            if (groupSelect.value === '__NEW_GROUP__') {
                customGroupInput.classList.remove('hidden');
                customGroupInput.focus();
            } else {
                customGroupInput.classList.add('hidden');
            }
        });
    }

    // Obsługa usuwania zakładki
    if (deleteBtn) {
        deleteBtn.addEventListener('click', async () => {
            const origGroup = origGroupInput ? origGroupInput.value : '';
            const origTitle = origTitleInput ? origTitleInput.value : '';
            const origUrl = origUrlInput ? origUrlInput.value : '';

            if (!origTitle) return;

            if (!confirm(`Czy na pewno chcesz usunąć zakładkę "${origTitle}"?`)) {
                return;
            }

            deleteBtn.disabled = true;
            deleteBtn.textContent = "Usuwanie...";

            try {
                const baseURL = window.pageData?.baseURL || '';
                const response = await fetch(`${baseURL}/api/bookmarks/delete`, {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({
                        group: origGroup,
                        title: origTitle,
                        url: origUrl
                    })
                });

                if (!response.ok) {
                    const errData = await response.text();
                    throw new Error(errData || 'Błąd podczas usuwania zakładki');
                }

                dialog.close();
                await reloadBookmarksView();
            } catch (err) {
                if (errorEl) {
                    errorEl.textContent = err.message || 'Wystąpił błąd podczas usuwania';
                    errorEl.classList.remove('hidden');
                }
                deleteBtn.disabled = false;
                deleteBtn.textContent = "Usuń";
            }
        });
    }

    // Obsługa wysyłki formularza (Dodawanie lub Edycja)
    if (form) {
        form.addEventListener('submit', async (e) => {
            e.preventDefault();

            if (errorEl) {
                errorEl.classList.add('hidden');
                errorEl.textContent = '';
            }

            let group = groupSelect ? groupSelect.value : '';
            if (group === '__NEW_GROUP__') {
                group = customGroupInput ? customGroupInput.value.trim() : '';
                if (!group) {
                    if (errorEl) {
                        errorEl.textContent = 'Podaj nazwę nowej kategorii';
                        errorEl.classList.remove('hidden');
                    }
                    return;
                }
            }

            const title = titleInput ? titleInput.value.trim() : '';
            const url = urlInput ? urlInput.value.trim() : '';
            const icon = iconInput ? iconInput.value.trim() : '';
            const mode = modeInput ? modeInput.value : 'add';

            if (!title || !url) {
                if (errorEl) {
                    errorEl.textContent = 'Tytuł i URL są wymagane';
                    errorEl.classList.remove('hidden');
                }
                return;
            }

            if (submitBtn) {
                submitBtn.disabled = true;
                submitBtn.textContent = 'Zapisywanie...';
            }

            try {
                const baseURL = window.pageData?.baseURL || '';
                let endpoint = `${baseURL}/api/bookmarks/add`;
                let payload = { group, title, url, icon };

                if (mode === 'edit') {
                    endpoint = `${baseURL}/api/bookmarks/edit`;
                    payload = {
                        originalGroup: origGroupInput ? origGroupInput.value : '',
                        originalTitle: origTitleInput ? origTitleInput.value : '',
                        originalURL: origUrlInput ? origUrlInput.value : '',
                        group,
                        title,
                        url,
                        icon
                    };
                }

                const response = await fetch(endpoint, {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify(payload)
                });

                if (!response.ok) {
                    const errData = await response.text();
                    throw new Error(errData || 'Błąd podczas zapisywania zakładki');
                }

                dialog.close();
                await reloadBookmarksView();
            } catch (err) {
                if (errorEl) {
                    errorEl.textContent = err.message || 'Wystąpił nieoczekiwany błąd';
                    errorEl.classList.remove('hidden');
                }
                if (submitBtn) {
                    submitBtn.disabled = false;
                    submitBtn.textContent = mode === 'edit' ? 'Zapisz zmiany' : 'Dodaj zakładkę';
                }
            }
        });
    }
}
