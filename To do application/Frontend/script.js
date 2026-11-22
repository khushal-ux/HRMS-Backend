
// Backend API address
const API_URL = "http://localhost:3000/tasks";

// Get HTML elements
const taskInput = document.getElementById("taskName");
const descriptionInput = document.getElementById("taskDescription");
const addButton = document.getElementById("addTaskBtn");
const taskList = document.getElementById("taskList");

// Load all tasks when page loads
document.addEventListener("DOMContentLoaded", () => {
    loadTasks();
});

// Add task button event
addButton.addEventListener("click", addTask);

// Function to add a new task
async function addTask() {

    const title = taskInput.value.trim();
    const description = descriptionInput.value.trim();

    if (!title) {
        alert("Please enter a task title");
        return;
    }

    try {
        const response = await fetch(API_URL, {
            method: "POST",

            headers: {
                "Content-Type": "application/json"
            },

            body: JSON.stringify({
                title: title,
                description: description
            })
        });

        const result = await response.json();

        if (!response.ok) {
            throw new Error(result.message || "Unable to add task");
        }

        taskInput.value = "";
        descriptionInput.value = "";

        loadTasks();

    } catch (error) {
        console.error("Error adding task:", error);
        alert("Could not add task. Please check the backend.");
    }
}

// Function to load all tasks
async function loadTasks() {

    try {
        const response = await fetch(API_URL);

        if (!response.ok) {
            throw new Error("Unable to fetch tasks");
        }

        const tasks = await response.json();

        displayTasks(tasks);

    } catch (error) {
        console.error("Error loading tasks:", error);

        taskList.innerHTML =
            '<p class="empty-message">Unable to load tasks. Check the backend server.</p>';
    }
}

// Function to display tasks
function displayTasks(tasks) {

    taskList.innerHTML = "";

    if (tasks.length === 0) {
        taskList.innerHTML =
            '<p class="empty-message">No tasks available. Add your first task!</p>';
        return;
    }

    tasks.forEach(task => {

        const taskCard = document.createElement("div");

        taskCard.className = task.completed
            ? "task-card completed"
            : "task-card";

        const title = document.createElement("h3");
        title.textContent = task.title;

        const description = document.createElement("p");
        description.textContent = task.description || "No description";

        const actions = document.createElement("div");
        actions.className = "task-actions";

        const completeButton = document.createElement("button");

        completeButton.className = "complete-btn";

        completeButton.textContent = task.completed
            ? "Mark Incomplete"
            : "Mark Complete";

        completeButton.addEventListener("click", () => {
            updateTask(task.id, !task.completed);
        });

        const deleteButton = document.createElement("button");

        deleteButton.className = "delete-btn";
        deleteButton.textContent = "Delete";

        deleteButton.addEventListener("click", () => {
            deleteTask(task.id);
        });

        actions.appendChild(completeButton);
        actions.appendChild(deleteButton);

        taskCard.appendChild(title);
        taskCard.appendChild(description);
        taskCard.appendChild(actions);

        taskList.appendChild(taskCard);

    });
}

// Function to update task completion status
async function updateTask(id, completed) {

    try {
        const response = await fetch(`${API_URL}/${id}`, {

            method: "PATCH",

            headers: {
                "Content-Type": "application/json"
            },

            body: JSON.stringify({
                completed: completed
            })
        });

        if (!response.ok) {
            throw new Error("Unable to update task");
        }

        loadTasks();

    } catch (error) {
        console.error("Error updating task:", error);
        alert("Could not update task");
    }
}

// Function to delete a task
async function deleteTask(id) {

    const confirmation = confirm(
        "Are you sure you want to delete this task?"
    );

    if (!confirmation) {
        return;
    }

    try {
        const response = await fetch(`${API_URL}/${id}`, {

            method: "DELETE"

        });

        if (!response.ok) {
            throw new Error("Unable to delete task");
        }

        loadTasks();

    } catch (error) {
        console.error("Error deleting task:", error);
        alert("Could not delete task");
    }
}
