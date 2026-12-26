;;; event-spec-test.el --- Tests of event-spec.el  -*- lexical-binding: t; -*-

;;; Commentary:

;; emacs -Q --batch -L . -l test/event-spec-test.el -f ert-run-tests-batch-and-exit
;;
;; With EVENT_SPEC set to an event-spec executable, the integration tests run the language
;; server through eglot, and through lsp-mode when it is installed.

;;; Code:

(require 'ert)
(require 'cl-lib)
(require 'eglot)
(require 'event-spec)
(event-spec-eglot-setup)

;; Emacs's own yaml-ts-mode needs a grammar; the tests need only a mode by that name.
(unless (fboundp 'yaml-mode)
  (define-derived-mode yaml-mode prog-mode "YAML"))

(defconst event-spec-test--executable (getenv "EVENT_SPEC"))

(defvar trusted-content)

(defun event-spec-test--write (dir file text)
  "Write TEXT to FILE under DIR."
  (let ((path (expand-file-name file dir)))
    (make-directory (file-name-directory path) t)
    (with-temp-file path (insert text))
    path))

(defmacro event-spec-test--with-dir (var &rest body)
  "Run BODY with VAR a new temporary directory, removed afterwards."
  (declare (indent 1))
  `(let ((,var (file-name-as-directory (make-temp-file "event-spec-test" t))))
     (unwind-protect (progn ,@body)
       (delete-directory ,var t))))

;;;; Without a server

(ert-deftest event-spec-test-workspace-root ()
  (event-spec-test--with-dir dir
    (event-spec-test--write dir "event-spec.yaml" "version: 1\n")
    (let ((inner (event-spec-test--write dir "plan/event-spec.yaml" "version: 1\n"))
          (source (event-spec-test--write dir "plan/sources/web.yaml" "name: web\n")))
      (should (equal (event-spec-workspace-root source) (file-name-directory inner)))
      (should (equal (event-spec-workspace-root (expand-file-name "other.yaml" dir)) dir))))
  (event-spec-test--with-dir dir
    (should-not (event-spec-workspace-root (expand-file-name "a.yaml" dir)))))

(ert-deftest event-spec-test-eglot-contact ()
  (event-spec-test--with-dir dir
    (event-spec-test--write dir "event-spec.yaml" "version: 1\n")
    (let ((buffer-file-name (expand-file-name "sources/web.yaml" dir))
          (event-spec-executable "/opt/event-spec"))
      (should (equal (event-spec-eglot-contact)
                     (list "/opt/event-spec" "lsp"
                           :initializationOptions
                           (list :root (directory-file-name dir) :requireWorkspace t))))))
  ;; Outside a workspace, the next entry for the mode.
  (event-spec-test--with-dir dir
    (with-temp-buffer
      (yaml-mode)
      (setq buffer-file-name (expand-file-name "a.yaml" dir))
      (let ((eglot-server-programs
             `((yaml-mode . event-spec-eglot-contact)
               (python-mode . ("pylsp"))
               ((yaml-mode yaml-ts-mode) . ("yaml-language-server" "--stdio")))))
        (should (equal (event-spec-eglot-contact) '("yaml-language-server" "--stdio"))))
      (let ((eglot-server-programs
             `((yaml-mode . event-spec-eglot-contact)
               (yaml-mode . ,(lambda (_interactive _project) '("other"))))))
        (should (equal (event-spec-eglot-contact) '("other"))))
      (let ((eglot-server-programs '((yaml-mode . event-spec-eglot-contact))))
        (should-error (event-spec-eglot-contact) :type 'user-error))
      (setq buffer-file-name nil))))

(ert-deftest event-spec-test-registered-with-eglot ()
  (should (cl-find #'event-spec-eglot-contact eglot-server-programs :key #'cdr)))

(ert-deftest event-spec-test-json ()
  (should (equal (event-spec--get '(:name "web") "name") "web"))
  (let ((table (make-hash-table :test #'equal)))
    (puthash "name" "web" table)
    (should (equal (event-spec--get table "name") "web")))
  (should-not (event-spec--get nil "name"))
  (should (equal (event-spec--list ["a" "b"]) '("a" "b"))))

(ert-deftest event-spec-test-labels ()
  (let ((event '(:namespace "shop" :name "order_placed" :eventName "Order Placed"
                 :versions [(:version "1-0-0" :status "active")
                            (:version "1-1-0" :status "draft" :published :json-false)]
                 :usage [(:source "web" :used :json-false)])))
    (should (equal (event-spec--event-label event)
                   "shop/order_placed  1-1-0 draft  Order Placed  unused"))
    (should (equal (event-spec--version-label '(:version "1-1-0" :status "draft" :published :json-false))
                   "1-1-0  draft  not published"))
    (should-not (event-spec--unused-p (plist-put (copy-sequence event) :usage [(:source "web" :used t)])))
    (should-not (event-spec--unused-p (plist-put (copy-sequence event) :usage [])))))

(ert-deftest event-spec-test-uri-path ()
  (should (equal (event-spec--uri-path "file:///w/specs/a%20b.yaml") "/w/specs/a b.yaml"))
  (should (equal (event-spec--uri-path "file:///C:/w/a.yaml") "C:/w/a.yaml")))

;;;; With the language server

(defun event-spec-test--workspace (dir)
  "Make a workspace in DIR with an event, a source and a destination."
  (let ((default-directory dir))
    (dolist (args '(("init" "shop")
                    ("new" "shop/order_placed")
                    ("new" "source" "web" "--language" "go")
                    ("new" "destination" "ga4" "--provider" "ga4")))
      (should (zerop (apply #'call-process event-spec-test--executable nil nil nil args))))))

(defun event-spec-test--wait (predicate)
  "Wait up to 10 seconds for PREDICATE."
  (let ((deadline (+ (float-time) 10)))
    (while (and (not (funcall predicate)) (< (float-time) deadline))
      (accept-process-output nil 0.05))
    (funcall predicate)))

(defmacro event-spec-test--answering (answers &rest body)
  "Run BODY with `completing-read' and `read-string' giving ANSWERS in order."
  (declare (indent 1))
  `(let ((queue (copy-sequence ,answers)))
     (cl-letf (((symbol-function 'completing-read) (lambda (&rest _) (pop queue)))
               ((symbol-function 'read-string) (lambda (&rest _) (pop queue))))
       ,@body)))

(defun event-spec-test--diagnostic-p ()
  "Whether the current buffer has a diagnostic from the server."
  ;; Flymake starts a check on an idle timer, which batch Emacs doesn't run.
  (flymake-start nil t)
  (cl-some (lambda (d) (string-match-p "language" (flymake-diagnostic-text d)))
           (flymake-diagnostics)))

(defun event-spec-test--eglot-servers ()
  "All the eglot servers running."
  (let (servers)
    (maphash (lambda (_ s) (setq servers (append s servers))) eglot--servers-by-project)
    servers))

(defun event-spec-test--print-events ()
  "Print the end of each eglot server's events buffer, to see what the server said."
  (dolist (server (event-spec-test--eglot-servers))
    (with-current-buffer (jsonrpc-events-buffer server)
      (message "--- eglot events:\n%s"
               (buffer-substring-no-properties (max (point-min) (- (point-max) 6000)) (point-max))))))

(ert-deftest event-spec-test-eglot ()
  (skip-unless event-spec-test--executable)
  (event-spec-test--with-dir dir
    (event-spec-test--workspace dir)
    (let ((event-spec-executable event-spec-test--executable)
          ;; Eglot runs Flymake only for trusted files, in an Emacs with `trusted-content'.
          (trusted-content :all)
          (eglot-sync-connect t)
          (eglot-autoreconnect nil)
          (source (expand-file-name "sources/web.yaml" dir)))
      (unwind-protect
          (progn
            ;; Batch Emacs doesn't run the idle timer eglot sends changes on, so the file
            ;; is invalid before it opens.
            (event-spec-test--write dir "sources/broken.yaml" "name: broken\nlanguage: cobol\n")
            (with-current-buffer (find-file-noselect (expand-file-name "sources/broken.yaml" dir))
              (yaml-mode)
              (apply #'eglot (eglot--guess-contact))
              (should (event-spec--eglot-server))
              (unless (event-spec-test--wait #'event-spec-test--diagnostic-p)
                (event-spec-test--print-events)
                (ert-fail "no diagnostics for sources/broken.yaml")))
            (with-current-buffer (find-file-noselect source)
              (yaml-mode)
              (eglot--maybe-activate-editing-mode)
              (should (event-spec--eglot-server)))

            ;; Find: events, their versions, sources and destinations.
            (with-current-buffer (get-file-buffer source)
              (event-spec-test--answering
                  (list (cl-find-if (lambda (l) (string-prefix-p "shop/order_placed" l))
                                    (mapcar #'event-spec--event-label
                                            (event-spec--list (event-spec--get (event-spec--catalog) "events")))))
                (event-spec-find-event))
              (should (equal buffer-file-name (expand-file-name "specs/shop/order_placed/1-0-0.yaml" dir))))

            (with-current-buffer (get-file-buffer source)
              (event-spec-test--answering '("ga4  ga4")
                (event-spec-find-destination))
              (should (equal (buffer-file-name (current-buffer))
                             (expand-file-name "destinations/ga4.yaml" dir))))

            ;; New: a source, an event and a version, each opened.
            (with-current-buffer (get-file-buffer source)
              (event-spec-test--answering '("app" "typescript")
                (call-interactively #'event-spec-new-source))
              (should (equal buffer-file-name (expand-file-name "sources/app.yaml" dir)))
              (should (string-match-p "language: typescript" (buffer-string))))

            (with-current-buffer (get-file-buffer source)
              (event-spec-test--answering '("shop/cart_viewed")
                (call-interactively #'event-spec-new-event))
              (should (equal buffer-file-name (expand-file-name "specs/shop/cart_viewed/1-0-0.yaml" dir)))
              (event-spec-test--answering '("major")
                (call-interactively #'event-spec-new-version))
              (should (equal buffer-file-name (expand-file-name "specs/shop/cart_viewed/2-0-0.yaml" dir))))

            (with-current-buffer (get-file-buffer source)
              (should-error (event-spec-new-event "cart_viewed") :type 'user-error)
              (should (equal (event-spec--get (event-spec-validate) "ok") :json-false))
              ;; A failed command says why: the source written invalid above.
              (let ((err (should-error (event-spec-generate) :type 'user-error)))
                (should (string-match-p "broken: unsupported language" (cadr err))))))
        (dolist (server (event-spec-test--eglot-servers))
          (ignore-errors (eglot-shutdown server)))
        (dolist (buffer (buffer-list))
          (when (and (buffer-file-name buffer) (string-prefix-p dir (buffer-file-name buffer)))
            (with-current-buffer buffer (set-buffer-modified-p nil))
            (kill-buffer buffer)))))))

(ert-deftest event-spec-test-new-workspace ()
  (skip-unless event-spec-test--executable)
  (event-spec-test--with-dir dir
    (let ((event-spec-executable event-spec-test--executable))
      (event-spec-new-workspace dir "shop" "server" "https://registry.example.com")
      (should (equal buffer-file-name (expand-file-name "event-spec.yaml" dir)))
      (should (string-match-p "registry.example.com" (buffer-string)))
      (kill-buffer)
      (should-error (event-spec-new-workspace dir "shop" "local") :type 'user-error))))

(ert-deftest event-spec-test-lsp-mode ()
  (skip-unless (and event-spec-test--executable (require 'lsp-mode nil t)))
  (event-spec-test--with-dir dir
    (event-spec-test--workspace dir)
    (let ((event-spec-executable event-spec-test--executable)
          (lsp-session-file (expand-file-name ".lsp-session" dir))
          (lsp-auto-guess-root nil)
          (lsp-enable-file-watchers nil)
          (lsp-restart 'ignore)
          (lsp-diagnostics-provider :flymake)
          (source (expand-file-name "sources/web.yaml" dir)))
      (unwind-protect
          (with-current-buffer (find-file-noselect source)
            (yaml-mode)
            (event-spec-lsp-setup)
            (cl-letf (((symbol-function 'lsp--suggest-project-root) (lambda () dir))
                      ((symbol-function 'lsp--find-root-interactively) (lambda (_session) dir)))
              (lsp-workspace-folders-add dir)
              (lsp))
            (should (event-spec-test--wait #'event-spec--lsp-workspace))
            (should (event-spec-test--wait
                     (lambda () (eq (lsp--workspace-status (event-spec--lsp-workspace)) 'initialized))))
            (event-spec-test--answering '("ga4  ga4")
              (event-spec-find-destination))
            (should (equal (buffer-file-name (current-buffer)) (expand-file-name "destinations/ga4.yaml" dir)))
            (with-current-buffer (get-file-buffer source)
              (event-spec-test--answering '("app" "go")
                (call-interactively #'event-spec-new-source))
              (should (equal buffer-file-name (expand-file-name "sources/app.yaml" dir)))))
        (ignore-errors (lsp-workspace-shutdown (event-spec--lsp-workspace)))
        (dolist (buffer (buffer-list))
          (when (and (buffer-file-name buffer) (string-prefix-p dir (buffer-file-name buffer)))
            (with-current-buffer buffer (set-buffer-modified-p nil))
            (kill-buffer buffer)))))))

(provide 'event-spec-test)
;;; event-spec-test.el ends here
