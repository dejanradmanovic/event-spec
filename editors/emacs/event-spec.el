;;; event-spec.el --- Event Spec tracking plans, with eglot or lsp-mode  -*- lexical-binding: t; -*-

;; Copyright (C) 2026 Dejan Radmanovic

;; Author: Dejan Radmanovic
;; URL: https://github.com/dejanradmanovic/event-spec
;; Version: 0.0.0
;; Package-Requires: ((emacs "29.1") (transient "0.4"))
;; Keywords: languages, tools

;; This program is free software: you can redistribute it and/or modify it under the terms
;; of the GNU Affero General Public License as published by the Free Software Foundation,
;; version 3.
;;
;; This program is distributed in the hope that it will be useful, but WITHOUT ANY
;; WARRANTY; without even the implied warranty of MERCHANTABILITY or FITNESS FOR A
;; PARTICULAR PURPOSE.  See the GNU Affero General Public License for more details.
;;
;; You should have received a copy of the GNU Affero General Public License along with
;; this program.  If not, see <https://www.gnu.org/licenses/>.

;;; Commentary:

;; Runs the event-spec language server, `event-spec lsp', for the YAML files of an Event
;; Spec workspace: the nearest folder, from a file's up, with an event-spec.yaml.  With
;; eglot or with lsp-mode, it gives diagnostics, completion and hover.
;;
;; `event-spec-find-event', `event-spec-find-source' and `event-spec-find-destination'
;; list the workspace's events, sources and destinations with `completing-read', and open
;; the one chosen.  `event-spec-dispatch' is a menu of the New commands, Validate,
;; Generate, Pull and Publish.
;;
;; Call `event-spec-eglot-setup' or `event-spec-lsp-setup' once, in your init file.  The
;; event-spec CLI must be on your PATH, or set `event-spec-executable'.

;;; Code:

(require 'cl-lib)
(require 'subr-x)
(require 'transient)
(require 'url-util)

(defgroup event-spec nil
  "Event Spec tracking plans."
  :group 'tools
  :prefix "event-spec-"
  :link '(url-link "https://event-spec.io/docs/editors/emacs"))

(defcustom event-spec-executable "event-spec"
  "The event-spec CLI: a name to find on PATH, or a path."
  :type 'string)

(defcustom event-spec-modes '(yaml-mode yaml-ts-mode)
  "The major modes of the YAML files the language server is for."
  :type '(repeat symbol))

(defconst event-spec--marker "event-spec.yaml"
  "The file that makes a folder an Event Spec workspace.")

;;;; The workspace

(defun event-spec-workspace-root (&optional path)
  "Return the workspace of PATH, or of the current buffer's file or directory.
That is the nearest folder, from it up, with an event-spec.yaml, or nil."
  (let ((path (or path buffer-file-name default-directory)))
    (when path
      (when-let ((dir (locate-dominating-file path event-spec--marker)))
        (file-name-as-directory (expand-file-name dir))))))

(defun event-spec--initialization-options (root)
  "The server's initialization options for the workspace at ROOT."
  ;; The server takes a path for root, and waits without a workspace.
  (list :root (directory-file-name root) :requireWorkspace t))

(defun event-spec--command ()
  "Return the command to start the language server with."
  (list event-spec-executable "lsp"))

;;;; JSON from either client: plists with keyword keys, or hash tables with string keys.

(defun event-spec--get (object key)
  "The value of KEY, a string, in the JSON OBJECT."
  (cond ((hash-table-p object) (gethash key object))
        ((and (listp object) (keywordp (car object))) (plist-get object (intern (concat ":" key))))))

(defun event-spec--list (value)
  "VALUE, a JSON array, as a list."
  (if (vectorp value) (append value nil) value))

;;;; Eglot

(defvar eglot-server-programs)
(defvar eglot--servers-by-project)
(declare-function eglot-current-server "eglot" ())
(declare-function jsonrpc-request "jsonrpc" (connection method params &rest args))
(declare-function project-current "project" (&optional maybe-prompt directory))
(declare-function eglot-initialization-options "eglot" (server))

(defun event-spec--mode-matches-p (spec mode)
  "Whether an `eglot-server-programs' entry's modes SPEC take MODE."
  (let ((specs (if (or (symbolp spec) (keywordp (cadr spec))) (list spec) spec)))
    (cl-some (lambda (s)
               (let ((sym (if (consp s) (car s) s)))
                 (and (symbolp sym) (provided-mode-derived-p mode sym))))
             specs)))

(defun event-spec-eglot-contact (&optional interactive project)
  "The eglot contact for the current buffer.
In an Event Spec workspace, the event-spec language server; elsewhere, the
next entry of `eglot-server-programs' for the buffer's mode, such as a YAML
language server.  INTERACTIVE and PROJECT are as eglot gives them."
  (if-let ((root (event-spec-workspace-root)))
      (append (event-spec--command)
              (list :initializationOptions (event-spec--initialization-options root)))
    (let* ((rest (cdr (cl-member #'event-spec-eglot-contact eglot-server-programs :key #'cdr)))
           (entry (cl-find-if (lambda (e) (event-spec--mode-matches-p (car e) major-mode)) rest))
           (contact (cdr entry)))
      (cond ((null entry)
             (user-error "No language server for %s outside an Event Spec workspace" major-mode))
            ((functionp contact)
             (if (eql (cdr (func-arity contact)) 1)
                 (funcall contact interactive)
               (funcall contact interactive project)))
            (t contact)))))

(defun event-spec--eglot-server ()
  "Return eglot's event-spec server for the current buffer's workspace, or nil.
That is the current buffer's server when it is event-spec's, or else the one
started for the workspace, for a buffer eglot doesn't manage."
  (when (and (featurep 'eglot) (boundp 'eglot--servers-by-project))
    (let ((ours (lambda (server)
                  (let ((caps (with-no-warnings (slot-value server 'capabilities))))
                    (event-spec--get (event-spec--get caps "experimental") "eventSpec"))))
          (root (event-spec-workspace-root))
          (current (eglot-current-server))
          found)
      (if (and current (funcall ours current))
          current
        (maphash (lambda (_project servers)
                   (dolist (server servers)
                     (when (and (not found) (funcall ours server)
                                (or (null root)
                                    (equal (plist-get (eglot-initialization-options server) :root)
                                           (directory-file-name root))))
                       (setq found server))))
                 eglot--servers-by-project)
        found))))

;;;###autoload
(defun event-spec-eglot-setup ()
  "Run the event-spec language server with eglot, in Event Spec workspaces.
Elsewhere, the YAML modes keep the language server eglot had for them."
  (require 'eglot)
  (unless (cl-find #'event-spec-eglot-contact eglot-server-programs :key #'cdr)
    (push (cons event-spec-modes #'event-spec-eglot-contact) eglot-server-programs)))

;;;; lsp-mode

(defvar lsp--cur-workspace)
(declare-function lsp-register-client "lsp-mode" (client))
(declare-function make-lsp-client "lsp-mode" (&rest args))
(declare-function lsp-stdio-connection "lsp-mode" (command &optional test-command))
(declare-function lsp-find-workspace "lsp-mode" (server-id &optional file-name))
(declare-function lsp-request "lsp-mode" (method params &rest args))

(defun event-spec--lsp-activate-p (file-name _mode)
  "Whether lsp-mode should start the server for FILE-NAME."
  (and file-name
       (apply #'derived-mode-p event-spec-modes)
       (event-spec-workspace-root file-name)
       t))

;;;###autoload
(defun event-spec-lsp-setup ()
  "Run the event-spec language server with lsp-mode, in Event Spec workspaces.
It runs alongside a YAML language server."
  (require 'lsp-mode)
  (let ((handlers (make-hash-table :test #'equal)))
    ;; The catalog is read each time a list opens.
    (puthash "event-spec/catalogChanged" #'ignore handlers)
    (lsp-register-client
     (make-lsp-client
      :new-connection (lsp-stdio-connection #'event-spec--command)
      :activation-fn #'event-spec--lsp-activate-p
      :add-on? t
      :server-id 'event-spec
      :initialization-options
      (lambda () (event-spec--initialization-options (event-spec-workspace-root)))
      :notification-handlers handlers))))

(defun event-spec--lsp-workspace ()
  "Return the lsp-mode workspace of event-spec's server for this buffer, or nil."
  (when (featurep 'lsp-mode)
    (lsp-find-workspace 'event-spec (or buffer-file-name default-directory))))

;;;; Requests

(defun event-spec--client ()
  "The running event-spec server: (eglot . SERVER) or (lsp . WORKSPACE)."
  (if-let ((server (event-spec--eglot-server)))
      (cons 'eglot server)
    (if-let ((workspace (event-spec--lsp-workspace)))
        (cons 'lsp workspace)
      (user-error "No event-spec language server: open a file of an Event Spec workspace with eglot or lsp-mode"))))

(defun event-spec--request (method &optional params)
  "Send METHOD with PARAMS to the event-spec server, and return its result.
A request the server fails signals a `user-error' with the server's message."
  (let ((client (event-spec--client)))
    (condition-case err
        (pcase client
          ;; A keyword: the jsonrpc of Emacs 29.1 sends no method for a string.
          (`(eglot . ,server) (jsonrpc-request server (intern (concat ":" method)) params))
          (`(lsp . ,workspace)
           (let ((lsp--cur-workspace workspace))
             (lsp-request method params))))
      (jsonrpc-error
       (user-error "%s" (or (alist-get 'jsonrpc-error-message (cdr err)) (error-message-string err))))
      (user-error (signal (car err) (cdr err)))
      (error (user-error "%s" (error-message-string err))))))

(defun event-spec--execute (command &rest arguments)
  "Run the server's COMMAND with ARGUMENTS, and return its result.
A command that writes a file returns its path, which opens."
  (let ((result (event-spec--request "workspace/executeCommand"
                                     (list :command command :arguments (vconcat arguments)))))
    (when-let ((path (event-spec--get result "path")))
      (find-file path))
    result))

;;;; Opening

(defun event-spec--uri-path (uri)
  "The local path of a file: URI."
  (let ((path (url-unhex-string (string-remove-prefix "file://" uri))))
    (if (string-match-p "\\`/[A-Za-z]:" path) (substring path 1) path)))

(defun event-spec-open-uri (uri)
  "Open URI: a file, or a registry item without one in a read-only buffer."
  (if (string-prefix-p "file:" uri)
      (find-file (event-spec--uri-path uri))
    (let ((text (event-spec--get (event-spec--request "event-spec/document" (list :uri uri)) "text"))
          (buffer (get-buffer-create (format "*event-spec %s*" (car (last (split-string uri "/")))))))
      (with-current-buffer buffer
        (let ((inhibit-read-only t))
          (erase-buffer)
          (insert (or text ""))
          (goto-char (point-min)))
        (when-let ((mode (cl-find-if #'fboundp event-spec-modes)))
          (funcall mode))
        (setq buffer-read-only t))
      (pop-to-buffer buffer))))

;;;; The catalog

(defun event-spec--catalog ()
  "The workspace's events, sources and destinations."
  (event-spec--request "event-spec/catalog"))

(defun event-spec--event-id (event)
  "EVENT's namespace/name."
  (format "%s/%s" (event-spec--get event "namespace") (event-spec--get event "name")))

(defun event-spec--unused-p (event)
  "Return non-nil when no scanned source that includes EVENT has a call to it."
  (let ((usage (event-spec--list (event-spec--get event "usage"))))
    (and usage (not (cl-some (lambda (u) (eq (event-spec--get u "used") t)) usage)))))

(defun event-spec--event-label (event)
  "EVENT as `event-spec-find-event' lists it."
  (let* ((versions (event-spec--list (event-spec--get event "versions")))
         (last (car (last versions))))
    (string-join
     (delq nil (list (event-spec--event-id event)
                     (and last (format "%s %s" (event-spec--get last "version") (event-spec--get last "status")))
                     (event-spec--get event "eventName")
                     (and (event-spec--unused-p event) "unused")))
     "  ")))

(defun event-spec--version-label (version)
  "VERSION of an event as `event-spec-find-event' lists it."
  (string-join
   (delq nil (list (event-spec--get version "version")
                   (event-spec--get version "status")
                   (and (eq (event-spec--get version "published") :json-false) "not published")
                   (and (eq (event-spec--get version "readOnly") t) "read-only")))
   "  "))

(defun event-spec--choose (prompt items label)
  "Read one of ITEMS with PROMPT, showing each as LABEL gives it."
  (let* ((table (mapcar (lambda (item) (cons (funcall label item) item)) items))
         (choice (completing-read prompt table nil t)))
    (cdr (assoc choice table))))

;;;###autoload
(defun event-spec-find-event ()
  "Open a version of one of the workspace's events, newest first."
  (interactive)
  (let ((events (event-spec--list (event-spec--get (event-spec--catalog) "events"))))
    (unless events (user-error "The workspace has no events"))
    (let* ((event (event-spec--choose "Event: " events #'event-spec--event-label))
           (versions (reverse (event-spec--list (event-spec--get event "versions"))))
           (version (if (cdr versions)
                        (event-spec--choose (format "%s version: " (event-spec--event-id event))
                                            versions #'event-spec--version-label)
                      (car versions))))
      (event-spec-open-uri (event-spec--get version "uri")))))

(defun event-spec--find-named (key detail prompt)
  "Open one of the catalog's KEY entries, with DETAIL, read with PROMPT."
  (let ((entries (event-spec--list (event-spec--get (event-spec--catalog) key))))
    (unless entries (user-error "The workspace has no %s" key))
    (let ((entry (event-spec--choose
                  prompt entries
                  (lambda (e) (format "%s  %s" (event-spec--get e "name") (or (event-spec--get e detail) ""))))))
      (event-spec-open-uri (event-spec--get entry "uri")))))

;;;###autoload
(defun event-spec-find-source ()
  "Open one of the workspace's sources."
  (interactive)
  (event-spec--find-named "sources" "language" "Source: "))

;;;###autoload
(defun event-spec-find-destination ()
  "Open one of the workspace's destinations."
  (interactive)
  (event-spec--find-named "destinations" "provider" "Destination: "))

;;;; New

(defun event-spec--choices (key)
  "Return the values the server has for KEY, such as languages."
  (event-spec--list (event-spec--get (event-spec--request "event-spec/choices") key)))

(defun event-spec--read-name (prompt)
  "Read a name with PROMPT, which must not be empty."
  (let ((name (string-trim (read-string prompt))))
    (when (string-empty-p name) (user-error "A name is required"))
    name))

;;;###autoload
(defun event-spec-new-event (event)
  "Make EVENT, namespace/name, as a draft, and open it."
  (interactive (list (event-spec--read-name "New event (namespace/name): ")))
  (unless (string-match-p "\\`[^/]+/[^/]+\\'" event)
    (user-error "Name the event as namespace/name"))
  (event-spec--execute "event-spec.new.event" (list :event event)))

;;;###autoload
(defun event-spec-new-source (name language)
  "Make the source NAME, generating LANGUAGE, and open it."
  (interactive
   (let ((name (event-spec--read-name "New source name: ")))
     (list name (completing-read (format "Language for %s: " name) (event-spec--choices "languages") nil t))))
  (event-spec--execute "event-spec.new.source" (list :name name :language language)))

;;;###autoload
(defun event-spec-new-destination (name provider)
  "Make the destination NAME, for PROVIDER, and open it."
  (interactive
   (let ((name (event-spec--read-name "New destination name: ")))
     (list name (completing-read (format "Provider for %s: " name) (event-spec--choices "providers") nil t))))
  (event-spec--execute "event-spec.new.destination" (list :name name :provider provider)))

(defun event-spec--event-spec-file ()
  "The current buffer's file, when it is an event spec."
  (and buffer-file-name
       (save-excursion
         (goto-char (point-min))
         (re-search-forward "^\\$schema:.*/schemas/event/" nil t))
       buffer-file-name))

;;;###autoload
(defun event-spec-new-version (bump)
  "Make the next version of this buffer's event spec, for BUMP, and open it.
BUMP is minor, for a change that breaks no caller, major, for a breaking one,
or patch, for one only to descriptions or metadata."
  (interactive
   (progn
     (unless (event-spec--event-spec-file) (user-error "Not an event spec"))
     (list (completing-read "Bump: " '("minor" "major" "patch") nil t nil nil "minor"))))
  (let ((file (or (event-spec--event-spec-file) (user-error "Not an event spec"))))
    (event-spec--execute "event-spec.new.version" (list :file (expand-file-name file) :bump bump))))

;;;###autoload
(defun event-spec-new-workspace (directory name registry &optional location)
  "Make event-spec.yaml in DIRECTORY for the workspace NAME, and open it.
REGISTRY is where the specs are kept: local, in the repository; git, with
LOCATION its remote; or server, with LOCATION its URL.  It runs event-spec
init, since without a workspace there is no server."
  (interactive
   (let* ((directory (read-directory-name "Workspace folder: " (or (event-spec--project-root) default-directory)))
          (name (read-string "Workspace name: " (file-name-nondirectory (directory-file-name directory))))
          (registry (completing-read "Where are the specs kept? " '("local" "git" "server") nil t nil nil "local"))
          (location (pcase registry
                      ("git" (read-string "Git remote: "))
                      ("server" (read-string "Registry server URL: ")))))
     (list directory name registry location)))
  (let* ((default-directory (file-name-as-directory (expand-file-name directory)))
         (args (append (list "init")
                       (unless (string-empty-p name) (list name))
                       (unless (equal registry "local") (list "--registry" registry))
                       (and (equal registry "git") location (list "--remote" location))
                       (and (equal registry "server") location (list "--url" location)))))
    (with-temp-buffer
      (unless (zerop (apply #'process-file event-spec-executable nil t nil args))
        (user-error "Running event-spec init failed: %s" (string-trim (buffer-string)))))
    (find-file (expand-file-name event-spec--marker default-directory))))

(defun event-spec--project-root ()
  "The current project's root, if there is one."
  (when-let ((project (and (fboundp 'project-current) (project-current))))
    (if (fboundp 'project-root) (project-root project) (car (last project)))))

;;;; Workspace and registry commands

;;;###autoload
(defun event-spec-validate ()
  "Check the workspace, as event-spec validate does."
  (interactive)
  (event-spec--execute "event-spec.validate"))

;;;###autoload
(defun event-spec-generate ()
  "Generate code for every source."
  (interactive)
  (event-spec--execute "event-spec.generate"))

;;;###autoload
(defun event-spec-pull ()
  "Fetch the git registry."
  (interactive)
  (event-spec--execute "event-spec.pull"))

;;;###autoload
(defun event-spec-publish (file)
  "Publish the event spec in FILE to a server registry.
FILE is by default the current buffer's."
  (interactive (list (or buffer-file-name (read-file-name "Publish: "))))
  (event-spec--execute "event-spec.publish" (expand-file-name file)))

;;;###autoload (autoload 'event-spec-dispatch "event-spec" nil t)
(transient-define-prefix event-spec-dispatch ()
  "Event Spec's commands."
  [["Find"
    ("e" "Event" event-spec-find-event)
    ("s" "Source" event-spec-find-source)
    ("d" "Destination" event-spec-find-destination)]
   ["New"
    ("w" "Workspace" event-spec-new-workspace)
    ("E" "Event" event-spec-new-event)
    ("S" "Source" event-spec-new-source)
    ("D" "Destination" event-spec-new-destination)
    ("v" "Version" event-spec-new-version)]
   ["Workspace"
    ("V" "Validate" event-spec-validate)
    ("g" "Generate" event-spec-generate)
    ("p" "Pull" event-spec-pull)
    ("P" "Publish" event-spec-publish)]])

(provide 'event-spec)
;;; event-spec.el ends here
